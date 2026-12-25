package summary

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/postgres"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

const (
	owner = "0190b3c4-0000-7000-8000-000000000001"
	other = "0190b3c4-0000-7000-8000-000000000002"
	// absent is a UUID that no link has.
	absent = "0190b3c4-0000-7000-8000-0000000000ff"

	host          = "app.localhost:8150"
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

// serve wires the routes of the summary and of the links over pool.
func serve(t *testing.T, db testkit.DB, pool *pgxpool.Pool) *fixture {
	t.Helper()
	f := &fixture{db: db, mux: http.NewServeMux(), log: &syncBuffer{}}
	logger := slog.New(slog.NewTextHandler(f.log, nil))
	routes, err := metrics.NewRoutes(f.mux, "http://"+host, logger, accounts{}, links.NewStore(pool))
	if err != nil {
		t.Fatal(err)
	}
	f.module = Register(routes, pool)
	if _, err := links.Register(f.mux, pool, logger, accounts{}, noLimit{}, links.Settings{
		AppURL: "http://" + host, ShortURL: "http://s.localhost:8150",
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

// newFixture is a fixture with its own database, whose sessions are in a time
// zone that is not UTC and not a whole number of hours from it.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := testkit.Postgres(t)
	pool, err := pgxpool.New(context.Background(), db.DSN+"&timezone=Asia%2FKolkata")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var zone string
	if err := pool.QueryRow(t.Context(), "SHOW timezone").Scan(&zone); err != nil || zone != "Asia/Kolkata" {
		t.Fatalf("time zone of the session = %q, %v", zone, err)
	}
	return serve(t, db, pool)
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

// visit stores an event of the link at each instant, creating the partitions.
func (f *fixture) visit(t *testing.T, id string, at ...time.Time) {
	t.Helper()
	events := store.New(f.db.Pool)
	lock, err := events.LockPartitions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release(t.Context())

	var link pgtype.UUID
	if err := link.Scan(id); err != nil {
		t.Fatal(err)
	}
	batch := make([]store.Event, len(at))
	for i, instant := range at {
		if _, err := lock.CreatePartitions(t.Context(), instant); err != nil {
			t.Fatal(err)
		}
		var event pgtype.UUID
		if err := f.db.Pool.QueryRow(t.Context(), "SELECT uuidv7()").Scan(&event); err != nil {
			t.Fatal(err)
		}
		batch[i] = store.Event{
			ID: event.Bytes, At: instant, LinkID: link.Bytes, IP: netip.MustParseAddr("203.0.113.9"),
		}
	}
	result, err := events.Insert(t.Context(), batch)
	if err != nil || result.Inserted != len(at) {
		t.Fatalf("insert = %+v, %v, want %d", result, err, len(at))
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

func (f *fixture) summaryOf(t *testing.T, account, id string) metrics.MetricsSummary {
	t.Helper()
	rec := f.send(t, account, id+"/metrics/summary")
	var answer metrics.MetricsSummary
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("summary = %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	return answer
}

func (f *fixture) seriesOf(t *testing.T, account, id, interval string) []metrics.TimeSeriesPoint {
	t.Helper()
	rec := f.send(t, account, id+"/metrics/timeseries?interval="+interval)
	var answer metrics.TimeSeries
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("series = %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if string(answer.Interval) != interval {
		t.Fatalf("interval = %q, want %q", answer.Interval, interval)
	}
	return answer.Points
}

func total(points []metrics.TimeSeriesPoint) (visits int64) {
	for _, point := range points {
		visits += point.Visits
	}
	return visits
}

func utc(text string) time.Time {
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		panic(err)
	}
	return at.UTC()
}
