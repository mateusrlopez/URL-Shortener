package metrics

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/postgres"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// signedIn is a session of one account.
type signedIn struct{}

func (signedIn) RequireAccount(next http.Handler) http.Handler { return next }

func (signedIn) AccountID(context.Context) (pgtype.UUID, bool) {
	return pgtype.UUID{Valid: true}, true
}

// slow runs a statement that takes wait on PostgreSQL.
func slow(ctx context.Context, pool *pgxpool.Pool, wait time.Duration) error {
	_, err := pool.Exec(ctx, "SELECT pg_sleep($1)", wait.Seconds())
	return err
}

type slowOwnerCheck struct {
	pool *pgxpool.Pool
	wait time.Duration
}

func (s slowOwnerCheck) OwnedLink(ctx context.Context, _ links.ID, _ string) (links.ID, error) {
	return links.ID{}, slow(ctx, s.pool, s.wait)
}

// AC-DSH-06: the owner check and the view, each within the limit of the pool,
// are 503 when together they pass the limit of the whole request.
func TestRequestLimit(t *testing.T) {
	t.Parallel()
	const (
		step = 5 * time.Second
		wait = 600 * time.Millisecond
	)
	db := testkit.Postgres(t)
	pool, err := postgres.NewPool(t.Context(), config.NewSecret(db.DSN), config.Pool{MaxConns: 1, Timeout: step})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	ask := func(limit time.Duration) *httptest.ResponseRecorder {
		mux := http.NewServeMux()
		routes, err := NewRoutes(mux, "http://app.localhost", slog.New(slog.DiscardHandler),
			signedIn{}, slowOwnerCheck{pool, wait})
		if err != nil {
			t.Fatal(err)
		}
		if routes.limit != requestLimit {
			t.Fatalf("limit = %s, want %s", routes.limit, requestLimit)
		}
		if limit != 0 {
			routes.limit = limit
		}
		routes.Handle("slow", func(w http.ResponseWriter, r *http.Request, _ links.ID) error {
			if err := slow(r.Context(), pool, wait); err != nil {
				return err
			}
			WriteJSON(w, "done")
			return nil
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
			"http://app.localhost/api/v1/links/any/metrics/slow", nil))
		return rec
	}

	if rec := ask(0); rec.Code != http.StatusOK {
		t.Fatalf("within the limit of the request = %d %s, want 200", rec.Code, rec.Body)
	}
	rec := ask(wait * 3 / 2)
	want := "{\"code\":\"query_timeout\",\"status\":503,\"title\":\"Service Unavailable\"}\n"
	if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != want {
		t.Errorf("over the limit of the request = %d %s, want 503 query_timeout", rec.Code, rec.Body)
	}
}
