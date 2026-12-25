package links

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// basePath is the prefix of the API, the server URL of api/openapi.yaml.
const basePath = "/api/v1"

// Accounts is what the links need of the identity module.
type Accounts interface {
	// RequireAccount answers 401 to a request without a session, and otherwise
	// runs next with the account in the context.
	RequireAccount(next http.Handler) http.Handler
	// AccountID is the account of a request that went through RequireAccount.
	AccountID(ctx context.Context) (pgtype.UUID, bool)
	// EmailVerified reports whether the account has a verified email now.
	EmailVerified(ctx context.Context, account pgtype.UUID) (bool, error)
}

// Settings are the addresses and the blocklist that creation works with.
type Settings struct {
	// AppURL is the public address of the web application. The API answers on
	// its host name only.
	AppURL string
	// ShortURL is the public address of the links, without a trailing slash.
	ShortURL string
	// Blocklist applies at creation only (AC-LNK-07).
	Blocklist Blocklist
}

// Module serves the links of the accounts.
type Module struct {
	store    *Store
	accounts Accounts
	limiter  Limiter
	logger   *slog.Logger
	shortURL string
	rules    destinationRules

	// now is the clock of the expiration and of the cooldown, and newKey draws
	// a key. Tests replace them before any request.
	now    func() time.Time
	newKey func() (string, error)
}

// Register adds the operations on links of the contract to mux, on the host name
// of the application only. pool is the management pool. limiter holds the limit
// of creation, per account, the only operation that is limited, and there is no
// module without one.
func Register(mux *http.ServeMux, pool *pgxpool.Pool, logger *slog.Logger,
	accounts Accounts, limiter Limiter, settings Settings,
) (*Module, error) {
	if limiter == nil {
		return nil, errors.New("no limiter for the creation of links")
	}
	app, err := url.Parse(settings.AppURL)
	if err != nil {
		return nil, fmt.Errorf("parse the address of the application: %w", err)
	}
	short, err := url.Parse(settings.ShortURL)
	if err != nil {
		return nil, fmt.Errorf("parse the short address: %w", err)
	}
	own := domains{}
	for _, address := range []struct{ setting, host string }{
		{"APP_URL", app.Hostname()}, {"SHORT_URL", short.Hostname()},
	} {
		domain, err := comparableHost(address.host)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", address.setting, err)
		}
		own[domain] = true
	}

	m := &Module{
		store:    NewStore(pool),
		accounts: accounts,
		limiter:  limiter,
		logger:   logger,
		shortURL: strings.TrimSuffix(settings.ShortURL, "/"),
		rules:    destinationRules{own: own, blocked: settings.Blocklist.domains},
		now:      time.Now,
		newKey:   func() (string, error) { return newKey(rand.Reader) },
	}
	// A pattern with a host matches that host only.
	mux.Handle("POST "+app.Hostname()+basePath+"/links", accounts.RequireAccount(m.limited(http.HandlerFunc(m.create))))
	m.registerManagement(mux, app.Hostname())
	return m, nil
}
