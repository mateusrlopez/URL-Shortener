package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// serveHost answers one request sent to host.
func serveHost(a *app, method, host, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = host
	rec := httptest.NewRecorder()
	a.public.Handler.ServeHTTP(rec, req)
	return rec
}

// The identity API answers on the host of APP_URL only, next to the routes that
// the redirect registers on every host.
func TestIdentityRoutesAnswerOnTheApplicationHostOnly(t *testing.T) {
	a := build(t, config.Config{})
	t.Cleanup(func() { a.accounts.Close(t.Context()) })
	// The patterns of the redirect: registering them must not panic.
	for _, pattern := range []string{"GET /{key}", "GET /a/{alias}"} {
		a.mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTeapot)
		})
	}

	const signup = "/api/v1/auth/signup"
	for _, host := range []string{"app.localhost", "app.localhost:8080", "app.localhost:8130"} {
		rec := serveHost(a, http.MethodPost, host, signup, "{")
		if rec.Code != http.StatusBadRequest || rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("POST %s%s = %d %s, want the API", host, signup, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
	for _, host := range []string{"s.localhost", "s.localhost:8080", "127.0.0.1", "other.localhost"} {
		if rec := serveHost(a, http.MethodPost, host, signup, "{"); rec.Code != http.StatusNotFound {
			t.Errorf("POST %s%s = %d, want 404", host, signup, rec.Code)
		}
		if rec := serveHost(a, http.MethodGet, host, "/api/v1/account", ""); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s/api/v1/account = %d, want 404", host, rec.Code)
		}
	}
	for _, host := range []string{"s.localhost", "app.localhost"} {
		for path, want := range map[string]int{
			"/healthz": http.StatusOK,
			// Not ready: it is not serving.
			"/readyz":    http.StatusServiceUnavailable,
			"/abc1234":   http.StatusTeapot,
			"/a/example": http.StatusTeapot,
		} {
			if rec := serveHost(a, http.MethodGet, host, path, ""); rec.Code != want {
				t.Errorf("GET %s%s = %d, want %d", host, path, rec.Code, want)
			}
		}
	}
}

// An SMTP server that accepts and never says anything does not hang the
// shutdown, and the database is closed only after the email is given up.
func TestShutdownWithAStuckSMTPServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	connected := make(chan net.Conn, 10)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			connected <- conn
		}
	}()

	db := testkit.Postgres(t)
	a := build(t, config.Config{
		HTTPAddr:    "127.0.0.1:0",
		MetricsAddr: "127.0.0.1:0",
		// Shorter than the limit of an SMTP step, so that only the shutdown
		// can end the delivery.
		ShutdownTimeout: time.Second,
		Database:        testDatabase(db.DSN),
		Mail:            config.Mail{SMTPAddr: listener.Addr().String(), From: "no-reply@app.localhost"},
	})

	for _, email := range []string{"one@example.com", "two@example.com", "three@example.com"} {
		rec := serveHost(a, http.MethodPost, "app.localhost", "/api/v1/auth/signup",
			`{"email":"`+email+`","password":"a long fictitious password"}`)
		if rec.Code != http.StatusAccepted {
			body, _ := io.ReadAll(rec.Body)
			t.Fatalf("sign-up = %d %s, want 202", rec.Code, body)
		}
	}
	conn := receive(t, connected)
	t.Cleanup(func() { _ = conn.Close() })

	start := time.Now()
	if err := a.shutdown(t.Context()); err != nil {
		t.Errorf("shutdown = %v, want nil: the email is dropped", err)
	}
	// Well below the limit of one step, which is 5 s.
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Errorf("shutdown took %s", elapsed)
	}
	if err := a.managementDB.Ping(t.Context()); err == nil {
		t.Error("the pool is open after the shutdown")
	}
}
