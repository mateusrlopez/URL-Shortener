// Package redirect answers the short addresses: GET /{key} and GET /a/{alias}.
// It has no tables, and learns about links from the links module.
package redirect

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
)

// Links resolves an address. Its errors never carry the key, the alias or the
// destination. An address that no link has is links.ErrNotFound.
type Links interface {
	ResolveKey(ctx context.Context, key string) (links.Target, error)
	ResolveAlias(ctx context.Context, alias string) (links.Target, error)
}

// Visits records the visits that resulted in a redirect.
type Visits interface {
	// Record takes one visit, with the raw headers, empty when absent. It
	// never waits and never fails: the redirect is answered whatever becomes of
	// the record.
	Record(link links.ID, referrer, userAgent, realIP string)
}

// resolveLimit bounds a whole resolution, which is several steps that the pool
// limits one by one, so that the 503 arrives before NGINX gives up (2 s).
const resolveLimit = 1500 * time.Millisecond

// statusClientClosed is what NGINX logs when a client leaves before the answer.
// Nothing receives it: it keeps such a request from counting as a server error.
const statusClientClosed = 499

// Handler answers the short addresses.
type Handler struct {
	links  Links
	visits Visits
	logger *slog.Logger
	now    func() time.Time

	// The causes of failed requests, each reported at a bounded rate.
	unresolved, panicked, unsendable report
}

// New returns a Handler that reads links from resolver, records visits in
// visits and reads the time from now, which is time.Now outside tests.
func New(resolver Links, visits Visits, logger *slog.Logger, now func() time.Time) *Handler {
	return &Handler{links: resolver, visits: visits, logger: logger, now: now}
}

// reserved are paths with the shape of a key that must keep answering as if the
// redirect did not exist: the root of the API, and /metrics, which only the
// internal port serves and NGINX hides.
var reserved = []string{"/api", "/metrics"}

// Register adds the routes to mux. Each one matches HEAD as well as GET.
//
// A path with a trailing slash or with more segments matches neither route, and
// gets the page of NotFoundPage. So does /a/. An empty segment, as in //x, makes mux
// redirect to the clean path before any route. An escaped slash stays inside its
// segment, and no key or alias has one, so it is an unknown address.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /{key}", func(w http.ResponseWriter, r *http.Request) {
		h.serve(w, r, h.links.ResolveKey, r.PathValue("key"))
	})
	mux.HandleFunc("GET /a/{alias}", func(w http.ResponseWriter, r *http.Request) {
		h.serve(w, r, h.links.ResolveAlias, r.PathValue("alias"))
	})
	for _, path := range reserved {
		// One pattern for each method: a pattern without a method would
		// conflict with "GET /{key}", and without these mux would answer 405.
		for _, method := range []string{
			http.MethodGet, http.MethodPost, http.MethodPut,
			http.MethodPatch, http.MethodDelete, http.MethodOptions,
		} {
			mux.HandleFunc(method+" "+path, unrouted)
		}
	}
}

// unrouted is the answer of a path without a route, in the log and the metrics
// too.
func unrouted(w http.ResponseWriter, r *http.Request) {
	r.Pattern = ""
	http.NotFound(w, r)
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request,
	resolve func(context.Context, string) (links.Target, error), address string,
) {
	ctx, cancel := context.WithTimeout(r.Context(), resolveLimit)
	defer cancel()

	target, err := resolve(ctx, address)
	switch {
	case errors.Is(err, links.ErrNotFound):
		writePage(w, notFoundPage)
	case err != nil && r.Context().Err() != nil:
		w.WriteHeader(statusClientClosed)
	case errors.Is(err, errReadLimit):
		// Counted in the metrics.
		writePage(w, unavailablePage)
	case errors.Is(err, errReadPanicked):
		// Apart, so that an outage does not hide a defect.
		h.panicked.log(r.Context(), h.logger, "link not resolved", "error", err)
		writePage(w, unavailablePage)
	case err != nil:
		h.unresolved.log(r.Context(), h.logger, "link not resolved", "error", err)
		writePage(w, unavailablePage)
	default:
		h.answer(w, r, target)
	}
}

// answer decides what a link does at this moment, after the read.
func (h *Handler) answer(w http.ResponseWriter, r *http.Request, target links.Target) {
	// A link is expired from the instant of its expiration on.
	expired := target.ExpiresAt != nil && !h.now().Before(*target.ExpiresAt)
	// When both happened, the first one decides (AC-RED-06). At the same instant
	// the link had already expired.
	switch {
	case expired && (target.DeactivatedAt == nil || !target.ExpiresAt.After(*target.DeactivatedAt)):
		writePage(w, expiredPage)
	case target.DeactivatedAt != nil:
		writePage(w, deactivatedPage)
	case !fitsHeader(target.Destination):
		h.unsendable.log(r.Context(), h.logger, "stored destination cannot be sent in a header")
		writePage(w, unavailablePage)
	default:
		// Every GET answered with 302 is a visit, and nothing else (AC-EVT-01,
		// AC-RED-10). X-Real-IP is set by NGINX, over whatever the client sent
		// (AC-EVT-03).
		if r.Method == http.MethodGet {
			h.visits.Record(target.LinkID, r.Referer(), r.UserAgent(), r.Header.Get("X-Real-IP"))
		}
		// Set by hand: http.Redirect rewrites some destinations.
		w.Header().Set("Location", target.Destination)
		w.Header().Set("Cache-Control", "no-store")
		// net/http would add it to the GET only (AC-RED-10).
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(http.StatusFound)
	}
}

// fitsHeader reports whether value reaches the client byte for byte as a header
// value. A control character, CR and LF among them, could break the response,
// and net/http would replace it or trim the spaces at the ends.
func fitsHeader(value string) bool {
	for i := range len(value) {
		if value[i] < ' ' || value[i] == 0x7f {
			return false
		}
	}
	return value != "" && value == strings.Trim(value, " ")
}
