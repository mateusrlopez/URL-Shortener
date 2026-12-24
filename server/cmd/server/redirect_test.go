package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// AC-RED-01, AC-RED-02: the instance serves both routes from its database.
func TestRedirectIsWired(t *testing.T) {
	db := testkit.Postgres(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "wired01", Destination: "https://example.com/key"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "wired", Destination: "https://example.com/alias"})
	server := testkit.RedisCache(t)
	a := build(t, config.Config{Database: testDatabase(db.DSN), RedisCache: testRedis(server.Addr)})
	t.Cleanup(a.redirectDB.Close)
	t.Cleanup(func() { _ = a.redisCache.Close() })

	for path, destination := range map[string]string{
		"/wired01": "https://example.com/key",
		"/a/Wired": "https://example.com/alias",
	} {
		rec := httptest.NewRecorder()
		a.public.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != destination {
			t.Errorf("GET %s = %d to %q, want 302 to %q", path, rec.Code, rec.Header().Get("Location"), destination)
		}
	}
	// The redirect pool, and not the management one, served them.
	if a.redirectDB.Stat().AcquireCount() == 0 || a.managementDB.Stat().AcquireCount() != 0 {
		t.Error("the redirect did not use its own pool")
	}
}

// AC-OPS-08 (partial): the instance caches in its Redis, and its internal port
// shows the lookups, declared from the start.
func TestCacheIsWired(t *testing.T) {
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "wired02"})
	// Registered before the instance, to run after it has closed its client.
	a := startWithRedis(t, testDatabase(db.DSN), testRedis(server.Addr))
	samples := func(want ...string) {
		t.Helper()
		_, body := get(t, a.client, a.metricURL+"/metrics")
		for _, sample := range want {
			if !strings.Contains(body, sample+"\n") {
				t.Errorf("/metrics misses %s", sample)
			}
		}
	}
	samples(`cache_lookups_total{result="hit"} 0`, `cache_lookups_total{result="miss"} 0`,
		`cache_lookups_total{result="error"} 0`, `cache_write_failures_total 0`)

	a.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for range 2 {
		if code, _ := get(t, a.client, a.publicURL+"/wired02"); code != http.StatusFound {
			t.Errorf("status = %d, want 302", code)
		}
	}
	samples(`cache_lookups_total{result="hit"} 1`, `cache_lookups_total{result="miss"} 1`)
}

// AC-OPS-08 (partial): the state of the circuit breaker, its changes, the
// bypasses and the refused reads are shown from the start, and the state is
// right when scraped with no traffic.
func TestProtectionIsWired(t *testing.T) {
	db := testkit.Postgres(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "wired03"})
	a := startConfig(t, config.Config{
		Database: testDatabase(db.DSN), RedisCache: testRedis(downRedis), ShutdownTimeout: waitLimit,
		Protection: config.Protection{BreakerFailures: 2, BreakerPause: time.Minute, ReadLimit: 1},
	}, nil)
	samples := func(want ...string) {
		t.Helper()
		_, body := get(t, a.client, a.metricURL+"/metrics")
		for _, sample := range want {
			if !strings.Contains(body, sample+"\n") {
				t.Errorf("/metrics misses %s", sample)
			}
		}
	}
	samples("cache_circuit_breaker_state 0", `cache_circuit_breaker_transitions_total{state="closed"} 0`,
		`cache_circuit_breaker_transitions_total{state="open"} 0`,
		`cache_circuit_breaker_transitions_total{state="half_open"} 0`,
		"cache_bypasses_total 0", "redirect_reads_refused_total 0")

	a.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for range 3 {
		if code, _ := get(t, a.client, a.publicURL+"/wired03"); code != http.StatusFound {
			t.Errorf("status = %d, want 302", code)
		}
	}
	samples("cache_circuit_breaker_state 1", `cache_circuit_breaker_transitions_total{state="open"} 1`,
		"cache_bypasses_total 2", `cache_lookups_total{result="error"} 1`, "cache_write_failures_total 1")
}

// The instance starts, is ready and redirects with Redis down, and closes its
// client on shutdown.
func TestStartsWithRedisDown(t *testing.T) {
	db := testkit.Postgres(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "noredis"})
	s := startWithRedis(t, testDatabase(db.DSN), testRedis(downRedis))
	s.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	for path, want := range map[string]int{"/healthz": 200, "/readyz": 200, "/noredis": 302} {
		if code, _ := get(t, s.client, s.publicURL+path); code != want {
			t.Errorf("GET %s = %d, want %d", path, code, want)
		}
	}
	s.stop()
	if err := receive(t, s.done); err != nil {
		t.Errorf("serve = %v", err)
	}
	if err := s.app.redisCache.Ping(t.Context()).Err(); !errors.Is(err, goredis.ErrClosed) {
		t.Errorf("Ping after the shutdown = %v, want a closed client", err)
	}
}
