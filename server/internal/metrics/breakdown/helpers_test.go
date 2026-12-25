package breakdown

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/summary"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/postgres"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

const (
	owner = "0190b3c4-0000-7000-8000-000000000001"
	other = "0190b3c4-0000-7000-8000-000000000002"
	// absent is a UUID that no link has.
	absent = "0190b3c4-0000-7000-8000-0000000000ff"

	host          = "app.localhost:8151"
	accountHeader = "Test-Account"
)

// accounts takes the account of a request from a header.
type accounts struct{}

type accountKey struct{}

func (accounts) RequireAccount(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var account pgtype.UUID
		if err := account.Scan(r.Header.Get(accountHeader)); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), accountKey{}, account)))
	})
}

func (accounts) AccountID(ctx context.Context) (pgtype.UUID, bool) {
	id, ok := ctx.Value(accountKey{}).(pgtype.UUID)
	return id, ok
}

func (accounts) EmailVerified(context.Context, pgtype.UUID) (bool, error) { return true, nil }

type noLimit struct{}

func (noLimit) Allow(context.Context, string, string) (time.Duration, bool) { return 0, true }

// syncBuffer is a log that several requests write.
type syncBuffer struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.String()
}

type fixture struct {
	db     testkit.DB
	mux    *http.ServeMux
	module *Module
	log    *syncBuffer
}

// serve wires the routes of the rankings, of the summary and of the links over
// pool.
func serve(t *testing.T, db testkit.DB, pool *pgxpool.Pool) *fixture {
	t.Helper()
	f := &fixture{db: db, mux: http.NewServeMux(), log: &syncBuffer{}}
	logger := slog.New(slog.NewTextHandler(f.log, nil))
	routes, err := metrics.NewRoutes(f.mux, "http://"+host, logger, accounts{}, links.NewStore(pool))
	if err != nil {
		t.Fatal(err)
	}
	f.module = Register(routes, pool)
	summary.Register(routes, pool)
	if _, err := links.Register(f.mux, pool, logger, accounts{}, noLimit{}, links.Settings{
		AppURL: "http://" + host, ShortURL: "http://s.localhost:8151",
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

// newFixture is a fixture with its own database.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := testkit.Postgres(t)
	return serve(t, db, db.Pool)
}

// limited is a management pool with the settings of the server.
func limited(t *testing.T, dsn string, conns int32, timeout time.Duration) *pgxpool.Pool {
	t.Helper()
	pool, err := postgres.NewPool(t.Context(), config.NewSecret(dsn), config.Pool{MaxConns: conns, Timeout: timeout})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// link creates a link of account with a key, and returns its ID.
func (f *fixture) link(t *testing.T, account, key string) string {
	t.Helper()
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: account, Key: key})
	return f.id(t, "key", key)
}

// id is the newest link with a value of a column.
func (f *fixture) id(t *testing.T, column, value string) string {
	t.Helper()
	var id string
	err := f.db.Pool.QueryRow(t.Context(),
		"SELECT id::text FROM links WHERE "+column+" = $1 ORDER BY id DESC LIMIT 1", value).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// values are what was extracted from a visit. nil is stored as NULL.
type values struct{ domain, browser, os, device *string }

// all has the same value in the four columns.
func all(value *string) values { return values{value, value, value, value} }

func ptr(s string) *string { return &s }

// partitions creates those of the days of the instants.
func (f *fixture) partitions(t *testing.T, at ...time.Time) {
	t.Helper()
	lock, err := store.New(f.db.Pool).LockPartitions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release(t.Context())
	for _, instant := range at {
		if _, err := lock.CreatePartitions(t.Context(), instant); err != nil {
			t.Fatal(err)
		}
	}
}

// visit stores n events of the link at an instant, with what was extracted as
// given: names that no user agent would give, and empty strings, which the
// pipeline stores as NULL.
func (f *fixture) visit(t *testing.T, id string, at time.Time, n int, v values) {
	t.Helper()
	f.partitions(t, at)
	_, err := f.db.Pool.Exec(t.Context(), `
		INSERT INTO access_events (occurred_at, id, link_id, referrer, user_agent, ip,
			referrer_domain, browser, os, device)
		SELECT $1, uuidv7(), $2, '', '', '203.0.113.9', $3, $4, $5, $6 FROM generate_series(1, $7::int)`,
		at, id, v.domain, v.browser, v.os, v.device, n)
	if err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) send(t *testing.T, account, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/links/"+path, nil)
	req.Host = host
	req.Header.Set(accountHeader, account)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	return rec
}

// get decodes the answer of a route that answers 200.
func (f *fixture) get(t *testing.T, account, path string, into any) {
	t.Helper()
	rec := f.send(t, account, path)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%s = %d %s", path, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) rankingsOf(t *testing.T, account, id string) metrics.Rankings {
	t.Helper()
	var answer metrics.Rankings
	f.get(t, account, id+"/metrics/rankings", &answer)
	return answer
}

// lists are the four rankings, by the name of each in the answer.
func lists(r metrics.Rankings) map[string][]metrics.RankingEntry {
	return map[string][]metrics.RankingEntry{
		"referrerDomains": r.ReferrerDomains, "browsers": r.Browsers,
		"operatingSystems": r.OperatingSystems, "devices": r.Devices,
	}
}

// text is a ranking as "name=visits", with "-" for the entry without a name.
func text(entries []metrics.RankingEntry) []string {
	out := []string{}
	for _, entry := range entries {
		name := "-"
		if entry.Name != nil {
			name = *entry.Name
		}
		out = append(out, name+"="+itoa(entry.Visits))
	}
	return out
}

func utc(value string) time.Time {
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		panic(err)
	}
	return at.UTC()
}
