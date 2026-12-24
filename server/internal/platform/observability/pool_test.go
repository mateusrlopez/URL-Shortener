package observability

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// scrape reads /metrics as the load script does, and returns every sample by
// its name and labels.
func scrape(t *testing.T, m *Metrics) map[string]float64 {
	t.Helper()
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d: %s", rec.Code, rec.Body)
	}
	samples := map[string]float64{}
	for line := range strings.Lines(rec.Body.String()) {
		name, value, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		number, err := strconv.ParseFloat(value, 64)
		if err == nil {
			samples[name] = number
		}
	}
	return samples
}

func newPool(t *testing.T, dsn string, size int32) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = size
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func expect(t *testing.T, samples map[string]float64, pool string, want map[string]float64) {
	t.Helper()
	for name, value := range want {
		sample := name + `{pool="` + pool + `"}`
		if got, ok := samples[sample]; !ok || got != value {
			t.Errorf("%s = %v (present: %v), want %v", sample, got, ok, value)
		}
	}
}

// The usage of each pool follows what is done with it, and a full pool shows the
// acquisitions that waited and the ones that were given up.
func TestPoolMetrics(t *testing.T) {
	db := testkit.Postgres(t)
	busy, quiet := newPool(t, db.DSN, 2), newPool(t, db.DSN, 3)
	m := NewMetrics()
	m.RegisterPool("redirect", busy)
	m.RegisterPool("management", quiet)

	expect(t, scrape(t, m), "redirect", map[string]float64{
		"db_pool_max_connections": 2, "db_pool_connections": 0, "db_pool_in_use_connections": 0,
		"db_pool_acquires_total": 0, "db_pool_waited_acquires_total": 0,
		"db_pool_canceled_acquires_total": 0, "db_pool_acquire_wait_seconds_total": 0,
	})

	acquire := func(ctx context.Context) *pgxpool.Conn {
		conn, err := busy.Acquire(ctx)
		if err != nil {
			t.Error(err)
		}
		return conn
	}
	first, second := acquire(t.Context()), acquire(t.Context())
	full := scrape(t, m)
	// Opening a connection is a wait too.
	expect(t, full, "redirect", map[string]float64{
		"db_pool_connections": 2, "db_pool_in_use_connections": 2, "db_pool_idle_connections": 0,
		"db_pool_acquires_total": 2, "db_pool_waited_acquires_total": 2,
	})
	waited := full[`db_pool_acquire_wait_seconds_total{pool="redirect"}`]
	if waited <= 0 || waited > 60 {
		t.Errorf("wait after opening two connections = %v s", waited)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := busy.Acquire(ctx); err == nil {
		t.Fatal("acquired from a full pool")
	}
	expect(t, scrape(t, m), "redirect", map[string]float64{
		"db_pool_acquires_total": 2, "db_pool_canceled_acquires_total": 1,
		"db_pool_acquire_wait_seconds_total": waited,
	})

	const held = 100 * time.Millisecond
	third := make(chan *pgxpool.Conn)
	go func() { third <- acquire(t.Context()) }()
	// Gives the third one the time to start waiting.
	time.Sleep(held)
	first.Release()
	conn := <-third
	after := scrape(t, m)
	expect(t, after, "redirect", map[string]float64{
		"db_pool_acquires_total": 3, "db_pool_waited_acquires_total": 3,
	})
	if more := after[`db_pool_acquire_wait_seconds_total{pool="redirect"}`] - waited; more < held.Seconds()/2 {
		t.Errorf("waiting for a release added %v s, want about %v", more, held.Seconds())
	}

	conn.Release()
	second.Release()
	expect(t, scrape(t, m), "redirect", map[string]float64{
		"db_pool_in_use_connections": 0, "db_pool_idle_connections": 2, "db_pool_connections": 2,
	})
	expect(t, scrape(t, m), "management", map[string]float64{
		"db_pool_max_connections": 3, "db_pool_connections": 0, "db_pool_acquires_total": 0,
	})

	families, err := m.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, family := range families {
		if !strings.HasPrefix(family.GetName(), "db_pool_") {
			continue
		}
		found++
		want := "GAUGE"
		if strings.HasSuffix(family.GetName(), "_total") {
			want = "COUNTER"
		}
		if got := family.GetType().String(); got != want {
			t.Errorf("%s is a %s, want %s", family.GetName(), got, want)
		}
	}
	if found != 8 {
		t.Errorf("pool metrics = %d, want 8", found)
	}
}

// A scrape reads memory only: it answers with the database down, while the pool
// closes and after it.
func TestPoolMetricsWithoutDatabase(t *testing.T) {
	// Nothing listens there.
	pool := newPool(t, "postgres://nobody:nothing@127.0.0.1:1/none?sslmode=disable", 1)
	m := NewMetrics()
	m.RegisterPool("redirect", pool)
	if err := pool.Ping(t.Context()); err == nil {
		t.Fatal("the database answered")
	}
	expect(t, scrape(t, m), "redirect", map[string]float64{
		"db_pool_max_connections": 1, "db_pool_in_use_connections": 0, "db_pool_acquires_total": 0,
	})

	closed := make(chan struct{})
	go func() {
		pool.Close()
		close(closed)
	}()
	scrape(t, m)
	<-closed
	expect(t, scrape(t, m), "redirect", map[string]float64{"db_pool_max_connections": 1})
}
