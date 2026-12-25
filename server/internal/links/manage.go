package links

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

const (
	// The page size of the list, as the contract says.
	defaultPageSize = 20
	maxPageSize     = 100
)

// firstPage is the position before the newest link: no UUID v7 reaches it.
var firstPage = ID{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}

// cursorEncoding writes a cursor, which is the ID of the last link of a page. It
// is opaque to clients, and says nothing about whose links follow: the query
// does, by the account of the session.
var cursorEncoding = base64.RawURLEncoding.Strict()

// registerManagement adds the routes that read and deactivate the links of an
// account, none of which needs a verified email.
func (m *Module) registerManagement(mux *http.ServeMux, host string) {
	route := func(method, path string, handle func(http.ResponseWriter, *http.Request, ID)) {
		mux.Handle(method+" "+host+basePath+path, m.accounts.RequireAccount(m.asOwner(handle)))
	}
	route(http.MethodGet, "/links", m.list)
	route(http.MethodGet, "/links/{linkId}", m.get)
	route(http.MethodPost, "/links/{linkId}/deactivate", m.deactivate)
}

// asOwner runs handle with the account of the session.
func (m *Module) asOwner(handle func(http.ResponseWriter, *http.Request, ID)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account, ok := m.accounts.AccountID(r.Context())
		if !ok {
			m.fail(w, r, "read the account", errors.New("no account in the request"))
			return
		}
		handle(w, r, ID(account.Bytes))
	})
}

// list answers GET /links: a page of the links of the account, newest first
// (AC-LNK-11).
func (m *Module) list(w http.ResponseWriter, r *http.Request, owner ID) {
	before, size, ok := pageOf(r.URL.RawQuery)
	if !ok {
		writeProblem(w, http.StatusBadRequest, problem.ProblemCodeInvalidRequest, nil)
		return
	}
	// One link more than the page tells whether another page follows, so that
	// the last one is never empty.
	records, err := m.store.listLinks(r.Context(), owner, before, size+1)
	if err != nil {
		m.fail(w, r, "list the links", err)
		return
	}
	page := LinkPage{}
	if len(records) > int(size) {
		records = records[:size]
		cursor := cursorEncoding.EncodeToString(records[size-1].ID[:])
		page.NextCursor = &cursor
	}
	// Never null, also without links.
	page.Items = make([]Link, len(records))
	for i, link := range records {
		page.Items[i] = m.apiLink(link)
	}
	writeJSON(w, http.StatusOK, page)
}

// pageOf reads the position and the size of a page from a query string. A
// parameter that is absent has its default, and one that is present is valid and
// given once.
func pageOf(rawQuery string) (before ID, size int32, ok bool) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return ID{}, 0, false
	}
	before, size = firstPage, defaultPageSize
	if values, given := query["limit"]; given {
		n, err := strconv.ParseUint(values[0], 10, 32)
		if len(values) != 1 || err != nil || n < 1 || n > maxPageSize {
			return ID{}, 0, false
		}
		size = int32(n)
	}
	if values, given := query["cursor"]; given {
		// The decoder skips line breaks, so the length of the text counts too.
		if len(values) != 1 || len(values[0]) != cursorEncoding.EncodedLen(len(before)) {
			return ID{}, 0, false
		}
		decoded, err := cursorEncoding.DecodeString(values[0])
		if err != nil || len(decoded) != len(before) {
			return ID{}, 0, false
		}
		before = ID(decoded)
	}
	return before, size, true
}

// get answers GET /links/{linkId}.
func (m *Module) get(w http.ResponseWriter, r *http.Request, owner ID) {
	id, ok := parseID(r.PathValue("linkId"))
	if !ok {
		writeNotFound(w)
		return
	}
	link, err := m.store.getLink(r.Context(), owner, id)
	if errors.Is(err, ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		m.fail(w, r, "read the link", err)
		return
	}
	writeJSON(w, http.StatusOK, m.apiLink(link))
}

// deactivate answers POST /links/{linkId}/deactivate (AC-LNK-09). The redirect
// stops within the lifetime of its cache (AC-RED-07).
func (m *Module) deactivate(w http.ResponseWriter, r *http.Request, owner ID) {
	id, ok := parseID(r.PathValue("linkId"))
	if !ok {
		writeNotFound(w)
		return
	}
	err := m.store.deactivate(r.Context(), owner, id, m.now())
	if errors.Is(err, ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		m.fail(w, r, "deactivate the link", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeNotFound is the one answer for a link that the account does not have,
// whoever has it, if anyone (AC-LNK-12).
func writeNotFound(w http.ResponseWriter) {
	writeProblem(w, http.StatusNotFound, problem.ProblemCodeNotFound, nil)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// A failed write means the client is gone, and there is no one to tell.
	_ = json.NewEncoder(w).Encode(body)
}
