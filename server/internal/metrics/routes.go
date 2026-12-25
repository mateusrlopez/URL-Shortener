// Package metrics holds what the dashboard routes of the metrics module share:
// the session, the host, the owner check and the answers of a failure. Each
// view of the dashboard is a package below this one, which registers its route
// with Routes.Handle. This package imports none of them.
package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

// basePath is the prefix of the API, the server URL of api/openapi.yaml.
const basePath = "/api/v1"

const (
	// statusClientClosedRequest records a request whose client left before the
	// answer, as in the other modules.
	statusClientClosedRequest = 499
	// queryCanceled is the SQLSTATE of a statement that PostgreSQL canceled,
	// which is what statement_timeout does.
	queryCanceled = "57014"
)

// requestLimit bounds a whole dashboard request, the owner check and the view
// together. The limit of the pool is per step, so the steps could add up past
// the 10 s that NGINX waits for an answer and that the HTTP server takes to
// write one. A request that long makes NGINX mark the instances as failed for
// app.localhost, which the redirects no longer share (AC-DSH-06). Over this
// limit, the answer is 503.
const requestLimit = 8 * time.Second

// ErrInvalidRequest is what a route returns for a parameter that it refuses,
// answered as 400 invalid_request.
var ErrInvalidRequest = errors.New("invalid request")

// Accounts is what the dashboard needs of the identity module.
type Accounts interface {
	// RequireAccount answers 401 to a request without a session, and otherwise
	// runs next with the account in the context.
	RequireAccount(next http.Handler) http.Handler
	// AccountID is the account of a request that went through RequireAccount.
	AccountID(ctx context.Context) (pgtype.UUID, bool)
}

// Links is what the dashboard needs of the links module.
type Links interface {
	// OwnedLink parses linkID and returns it if owner has that link, and
	// links.ErrNotFound if not.
	OwnedLink(ctx context.Context, owner links.ID, linkID string) (links.ID, error)
}

// ViewFunc answers a request about a link that its account owns. It either
// writes the answer and returns nil, or writes nothing and returns the error,
// which Routes answers:
//
//   - ErrInvalidRequest: 400 invalid_request
//   - links.ErrNotFound: 404 not_found
//   - a time limit of the database: 503 query_timeout (AC-DSH-06)
//   - anything else: 500 internal_error
type ViewFunc func(w http.ResponseWriter, r *http.Request, link links.ID) error

// Routes registers the dashboard routes.
type Routes struct {
	mux      *http.ServeMux
	host     string
	logger   *slog.Logger
	accounts Accounts
	links    Links
	// limit is requestLimit. Tests shorten it before any request.
	limit time.Duration
}

// NewRoutes returns the Routes that add to mux, on the host name of appURL
// only. linkStore reads through the management pool, so that the time limit of
// the dashboard covers the owner check too.
func NewRoutes(mux *http.ServeMux, appURL string, logger *slog.Logger, accounts Accounts, linkStore Links) (*Routes, error) {
	app, err := url.Parse(appURL)
	if err != nil {
		return nil, fmt.Errorf("parse the address of the application: %w", err)
	}
	// Without a host, a route would answer on every one.
	if app.Hostname() == "" {
		return nil, errors.New("the address of the application has no host")
	}
	return &Routes{mux: mux, host: app.Hostname(), logger: logger, accounts: accounts, links: linkStore, limit: requestLimit}, nil
}

// Handle registers GET /api/v1/links/{linkId}/metrics/{view}. serve runs only
// for a request with a session whose account owns the link: without one the
// answer is 401, and for any other link 404, the same as of the routes of the
// links (AC-LNK-12). No verified email is needed. The context of the request
// that serve receives ends at the limit of the whole request.
func (rt *Routes) Handle(view string, serve ViewFunc) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account, ok := rt.accounts.AccountID(r.Context())
		if !ok {
			rt.fail(w, r, "read the account", errors.New("no account in the request"))
			return
		}
		link, err := rt.links.OwnedLink(r.Context(), links.ID(account.Bytes), r.PathValue("linkId"))
		if err != nil {
			rt.fail(w, r, "check the owner", err)
			return
		}
		if err := serve(w, r, link); err != nil {
			rt.fail(w, r, "read the "+view, err)
		}
	})
	// A pattern with a host matches that host only.
	rt.mux.Handle("GET "+rt.host+basePath+"/links/{linkId}/metrics/"+view, rt.accounts.RequireAccount(rt.bounded(handler)))
}

// bounded ends the context of the request at the limit of the whole request.
func (rt *Routes) bounded(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), rt.limit)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// WriteJSON answers 200 with body.
func WriteJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	// A failed write means the client is gone, and there is no one to tell.
	_ = json.NewEncoder(w).Encode(body)
}

// fail answers for an error. The log says which step failed and what kind of
// error it was, never its message, which may quote a value.
func (rt *Routes) fail(w http.ResponseWriter, r *http.Request, step string, err error) {
	switch {
	case errors.Is(err, links.ErrNotFound):
		writeProblem(w, http.StatusNotFound, problem.ProblemCodeNotFound)
	case errors.Is(err, ErrInvalidRequest):
		writeProblem(w, http.StatusBadRequest, problem.ProblemCodeInvalidRequest)
	// The client left, which is no fault of the server, and no timeout.
	case errors.Is(r.Context().Err(), context.Canceled) && (errors.Is(err, context.Canceled) || canceled(err)):
		w.WriteHeader(statusClientClosedRequest)
	case timedOut(err):
		rt.logger.WarnContext(r.Context(), "metrics request over the time limit", "step", step, "reason", reason(err))
		writeProblem(w, http.StatusServiceUnavailable, problem.ProblemCodeQueryTimeout)
	default:
		rt.logger.ErrorContext(r.Context(), "metrics request failed", "step", step, "reason", reason(err))
		writeProblem(w, http.StatusInternalServerError, problem.ProblemCodeInternalError)
	}
}

// canceled reports whether PostgreSQL canceled the statement.
func canceled(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == queryCanceled
}

// timedOut reports whether err is a time limit of a pool: a statement that
// PostgreSQL canceled, a wait for a connection that ran out, or a client that
// gave up on a server that did not answer. See the package postgres.
func timedOut(err error) bool {
	var network net.Error
	return canceled(err) || errors.Is(err, context.DeadlineExceeded) ||
		errors.As(err, &network) && network.Timeout()
}

// reason describes an error without its message.
func reason(err error) string {
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &pg):
		return "database error, SQLSTATE " + pg.Code
	case errors.Is(err, context.Canceled):
		return "canceled"
	case timedOut(err):
		return "timeout"
	default:
		return fmt.Sprintf("error of type %T", err)
	}
}

func writeProblem(w http.ResponseWriter, status int, code problem.ProblemCode) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem.Problem{Title: http.StatusText(status), Status: status, Code: code})
}
