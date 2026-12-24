// Package identity holds accounts, passwords, sessions and the email sent about
// them. It owns the tables users, sessions, refresh_tokens and email_tokens.
package identity

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/identity/internal/db"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
)

// basePath is the prefix of the API, the server URL of api/openapi.yaml.
const basePath = "/api/v1"

// Module is the identity module of one instance.
type Module struct {
	// pool is for the transactions.
	pool    *pgxpool.Pool
	queries *db.Queries
	logger  *slog.Logger
	// appURL is the public address of the web application, without a trailing
	// slash.
	appURL string
	// now is the clock of the tokens. Tests replace it before any request.
	now    func() time.Time
	hasher *hasher
	mailer *mailer
	outbox *outbox

	// limiter limits the authentication routes.
	limiter Limiter

	// jwtSecret signs the access tokens.
	jwtSecret config.Secret
	// dummyHash is checked when there is no password to check.
	dummyHash string
}

var _ ServerInterface = (*Module)(nil)

// Register adds the identity routes of the API to mux, on the host name of
// appURL only, and starts the workers that send email. Close stops them.
//
// pool is the management pool. appURL, mail and jwtSecret are already validated
// by the configuration. limiter holds the limit of the authentication routes.
func Register(ctx context.Context, mux *http.ServeMux, pool *pgxpool.Pool, logger *slog.Logger,
	appURL string, mail config.Mail, jwtSecret config.Secret, limiter Limiter,
) *Module {
	m := &Module{
		pool:    pool,
		queries: db.New(pool),
		logger:  logger,
		appURL:  appURL,
		now:     time.Now,
		hasher:  newHasher(),
		mailer:  newMailer(mail),

		limiter: limiter,

		jwtSecret: jwtSecret,
		dummyHash: newDummyHash(),
	}
	m.outbox = newOutbox(ctx, m.deliver)

	// A pattern with a host matches that host only, so the other domain does
	// not get the API. The error is impossible: the configuration parsed it.
	var host string
	if u, err := url.Parse(appURL); err == nil {
		host = u.Hostname()
	}
	HandlerWithOptions(m, StdHTTPServerOptions{
		BaseURL:    host + basePath,
		BaseRouter: mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, _ error) {
			writeInvalidRequest(w)
		},
	})
	return m
}

// Close sends the pending email until ctx is done, then drops what is left. No
// goroutine of the module is running when it returns. Email of requests that
// are still running afterwards is dropped.
func (m *Module) Close(ctx context.Context) {
	if dropped := m.outbox.close(ctx); dropped > 0 {
		m.logger.Warn("pending email dropped on shutdown", "count", dropped)
	}
}
