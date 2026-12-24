package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

func logInFrom(a *app, ip string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader("{"))
	req.Host = "app.localhost"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Real-IP", ip)
	rec := httptest.NewRecorder()
	a.public.Handler.ServeHTTP(rec, req)
	return rec
}

// AC-LIM-04, AC-LIM-05, AC-OPS-05 (partial): the instances take the limit from
// the configuration, share it through redis-state, and keep it, each on its
// own, when redis-state is down.
func TestInstancesLimitTheAuthenticationRoutes(t *testing.T) {
	limit := config.RateLimit{
		AuthRequests: 2, AuthWindow: time.Hour,
		Timeout: time.Second, PoolSize: 2, LocalCounters: 100,
	}
	want := func(t *testing.T, a *app, status int) {
		t.Helper()
		rec := logInFrom(a, "192.0.2.1")
		if rec.Code != status {
			t.Errorf("login = %d %s, want %d", rec.Code, rec.Body, status)
		}
		if status != http.StatusTooManyRequests {
			return
		}
		// The window of the configuration, less what the test took.
		seconds, err := strconv.Atoi(rec.Header().Get("Retry-After"))
		if err != nil || seconds < 3500 || seconds > 3600 {
			t.Errorf("Retry-After = %q, want close to 3600", rec.Header().Get("Retry-After"))
		}
	}
	instance := func(t *testing.T, redisState string) *app {
		a := build(t, config.Config{RateLimit: limit, RedisState: testRedis(redisState)})
		t.Cleanup(func() { _ = a.shutdown(t.Context()) })
		return a
	}

	t.Run("redis-state up", func(t *testing.T) {
		addr := testkit.RedisState(t).Addr
		// Not reused while an instance is connected: they end first.
		one, two := instance(t, addr), instance(t, addr)
		want(t, one, http.StatusBadRequest)
		want(t, two, http.StatusBadRequest)
		want(t, one, http.StatusTooManyRequests)
		want(t, two, http.StatusTooManyRequests)
	})
	t.Run("redis-state down", func(t *testing.T) {
		one, two := instance(t, downRedis), instance(t, downRedis)
		for _, a := range []*app{one, two} {
			want(t, a, http.StatusBadRequest)
			want(t, a, http.StatusBadRequest)
			want(t, a, http.StatusTooManyRequests)
		}
	})
}
