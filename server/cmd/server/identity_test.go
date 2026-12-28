package main

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strconv"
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
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	a.public.Handler.ServeHTTP(rec, req)
	return rec
}

// The identity API answers on the host of APP_URL only, next to the routes that
// the redirect registers on every host.
func TestIdentityRoutesAnswerOnTheApplicationHostOnly(t *testing.T) {
	a := build(t, config.Config{})
	t.Cleanup(func() { a.accounts.Close(t.Context()) })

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
		for path, want := range map[string]struct {
			status      int
			contentType string
		}{
			"/healthz": {http.StatusOK, "text/plain; charset=utf-8"},
			// Not ready: it is not serving.
			"/readyz": {http.StatusServiceUnavailable, "text/plain; charset=utf-8"},
			// The page of the redirect, whose database is down in this test.
			"/abc1234":   {http.StatusServiceUnavailable, "text/html; charset=utf-8"},
			"/a/example": {http.StatusServiceUnavailable, "text/html; charset=utf-8"},
			// No route: the page of the redirect too, but not for the API.
			"/abc/def":  {http.StatusNotFound, "text/html; charset=utf-8"},
			"/api/none": {http.StatusNotFound, "text/plain; charset=utf-8"},
		} {
			rec := serveHost(a, http.MethodGet, host, path, "")
			if contentType := rec.Header().Get("Content-Type"); rec.Code != want.status || contentType != want.contentType {
				t.Errorf("GET %s%s = %d %s, want %d %s", host, path, rec.Code, contentType, want.status, want.contentType)
			}
		}
	}
}

// AC-AUT-12: the instance refuses a request from another origin before any
// route, and takes the port of the Host into account.
func TestOtherOriginsAreRefused(t *testing.T) {
	a := build(t, config.Config{})
	t.Cleanup(func() { a.accounts.Close(t.Context()) })

	for origin, want := range map[string]int{
		"http://app.localhost:8080": http.StatusBadRequest,
		"http://app.localhost:8081": http.StatusForbidden,
		"http://s.localhost:8080":   http.StatusForbidden,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/signup", strings.NewReader("{"))
		req.Host = "app.localhost:8080"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		a.public.Handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("Origin %s = %d %s, want %d", origin, rec.Code, rec.Body, want)
		}
	}
}

// slowSMTPServer accepts every message, after a delay before its greeting. It
// returns its address and a channel with the text of each message it took.
func slowSMTPServer(t *testing.T, delay time.Duration) (string, <-chan string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	messages := make(chan string, 100)
	serve := func(conn net.Conn) {
		defer func() { _ = conn.Close() }()
		in := textproto.NewReader(bufio.NewReader(conn))
		time.Sleep(delay)
		_, _ = io.WriteString(conn, "220 test ready\r\n")
		for {
			line, err := in.ReadLine()
			if err != nil {
				return
			}
			reply := "250 ok"
			switch line {
			case "DATA":
				_, _ = io.WriteString(conn, "354 go on\r\n")
				data, err := in.ReadDotBytes()
				if err != nil {
					return
				}
				// Sent before the reply that the client waits for.
				messages <- string(data)
			case "QUIT":
				reply = "221 bye"
			}
			_, _ = io.WriteString(conn, reply+"\r\n")
		}
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serve(conn)
		}
	}()
	return listener.Addr().String(), messages
}

// AC-OPS-07: the shutdown sends the email that is still pending.
func TestShutdownSendsPendingEmail(t *testing.T) {
	// The delay keeps messages queued when the shutdown starts.
	addr, messages := slowSMTPServer(t, 200*time.Millisecond)
	db := testkit.Postgres(t)
	a := build(t, config.Config{
		HTTPAddr:        "127.0.0.1:0",
		MetricsAddr:     "127.0.0.1:0",
		ShutdownTimeout: waitLimit,
		Database:        testDatabase(db.DSN),
		Mail:            config.Mail{SMTPAddr: addr, From: "no-reply@app.localhost"},
	})

	const n = 8
	for i := range n {
		rec := serveHost(a, http.MethodPost, "app.localhost", "/api/v1/auth/signup",
			`{"firstName":"Ana","lastName":"Lima","email":"person`+strconv.Itoa(i)+`@example.com","password":"a long fictitious password"}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("sign-up = %d %s, want 202", rec.Code, rec.Body)
		}
	}
	if err := a.shutdown(t.Context()); err != nil {
		t.Errorf("shutdown = %v, want nil", err)
	}

	if got := len(messages); got != n {
		t.Errorf("messages sent when the shutdown returned = %d, want %d", got, n)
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
			`{"firstName":"Ana","lastName":"Lima","email":"`+email+`","password":"a long fictitious password"}`)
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
