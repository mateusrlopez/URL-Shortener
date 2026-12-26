package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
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

// AC-LIM-02 to AC-LIM-05, AC-OPS-05, AC-AUT-12: with the real identity module,
// the instances take the limit of creation from the configuration and share it,
// apart from those of authentication, or keep it each on its own when
// redis-state is down. Requests without a session or from another origin do not
// count.
func TestInstancesLimitLinkCreation(t *testing.T) {
	limit := config.RateLimit{
		AuthRequests: 3, AuthWindow: time.Hour,
		LinkRequests: 4, LinkWindow: 2 * time.Hour,
		Timeout: time.Second, PoolSize: 2, LocalCounters: 100,
	}
	const account = `{"firstName":"Ana","lastName":"Lima","email":"person@example.com","password":"a long fictitious password"}`

	send := func(a *app, path, body, ip, origin string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body))
		req.Host = "app.localhost:8080"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Real-IP", ip)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		a.public.Handler.ServeHTTP(rec, req)
		return rec
	}
	want := func(t *testing.T, rec *httptest.ResponseRecorder, status int) {
		t.Helper()
		if rec.Code != status {
			t.Errorf("answer = %d %s, want %d", rec.Code, rec.Body, status)
		}
	}
	create := func(a *app, cookies []*http.Cookie) *httptest.ResponseRecorder {
		return send(a, "/api/v1/links", `{"destination":"https://example.com/"}`, "192.0.2.1", "", cookies)
	}
	refused := func(t *testing.T, rec *httptest.ResponseRecorder) {
		t.Helper()
		want(t, rec, http.StatusTooManyRequests)
		// The window of creation, less what the test took.
		seconds, err := strconv.Atoi(rec.Header().Get("Retry-After"))
		if err != nil || seconds < 7100 || seconds > 7200 {
			t.Errorf("Retry-After = %q, want close to 7200", rec.Header().Get("Retry-After"))
		}
	}
	// setUp returns two instances over a database of their own, with the
	// session of a verified account.
	setUp := func(t *testing.T, redisState string) (one, two *app, session []*http.Cookie) {
		t.Helper()
		addr, messages := slowSMTPServer(t, 0)
		db := testkit.Postgres(t)
		instance := func() *app {
			a := build(t, config.Config{
				RateLimit: limit, RedisState: testRedis(redisState), Database: testDatabase(db.DSN),
				Mail:            config.Mail{SMTPAddr: addr, From: "no-reply@app.localhost"},
				ShutdownTimeout: waitLimit,
			})
			t.Cleanup(func() { _ = a.shutdown(context.WithoutCancel(t.Context())) })
			return a
		}
		one, two = instance(), instance()
		want(t, send(one, "/api/v1/auth/signup", account, "192.0.2.9", "", nil), http.StatusAccepted)
		token := regexp.MustCompile(`#token=([A-Za-z0-9_-]+)`).FindStringSubmatch(receive(t, messages))
		if token == nil {
			t.Fatal("no verification link")
		}
		want(t, send(one, "/api/v1/auth/verify-email", `{"token":"`+token[1]+`"}`, "192.0.2.9", "", nil),
			http.StatusNoContent)
		login := send(one, "/api/v1/auth/login", account, "192.0.2.9", "", nil)
		session = login.Result().Cookies()
		if len(session) == 0 {
			t.Fatalf("login = %d %s", login.Code, login.Body)
		}
		return one, two, session
	}

	t.Run("redis-state up", func(t *testing.T) {
		// Not reused while an instance is connected: they end first.
		one, two, session := setUp(t, testkit.RedisState(t).Addr)
		for range 6 {
			want(t, create(one, nil), http.StatusUnauthorized)
			want(t, send(one, "/api/v1/links", "{}", "192.0.2.1", "http://evil.example", session),
				http.StatusForbidden)
		}
		// The limit of login of this address, used up, does not stop creation.
		for range 3 {
			want(t, send(one, "/api/v1/auth/login", "{", "192.0.2.1", "", nil), http.StatusBadRequest)
		}
		want(t, send(one, "/api/v1/auth/login", "{", "192.0.2.1", "", nil), http.StatusTooManyRequests)
		for i := range 4 {
			want(t, create([]*app{one, two}[i%2], session), http.StatusCreated)
		}
		refused(t, create(one, session))
		refused(t, create(two, session))
		// Nor does that of creation stop a login.
		want(t, send(two, "/api/v1/auth/login", account, "192.0.2.9", "", nil), http.StatusNoContent)
	})
	t.Run("redis-state down", func(t *testing.T) {
		one, two, session := setUp(t, downRedis)
		for _, a := range []*app{one, two} {
			for range 4 {
				want(t, create(a, session), http.StatusCreated)
			}
			refused(t, create(a, session))
		}
	})
}
