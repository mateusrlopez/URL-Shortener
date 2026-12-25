package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// AC-DSH-06, AC-LNK-12: with the real identity module and the two pools of an
// instance, a dashboard reads nothing through the redirect pool and over its
// time limit is 503 while a redirect answers, no session is 401 and another host does not serve the routes.
func TestDashboardIsWired(t *testing.T) {
	const account = "0190b3c4-0000-7000-8000-000000000001"
	db := testkit.Postgres(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Owner: account, Key: "Wired77", Destination: "https://example.com/w"})
	var id string
	if err := db.Pool.QueryRow(t.Context(), "SELECT id::text FROM links").Scan(&id); err != nil {
		t.Fatal(err)
	}
	database := testDatabase(db.DSN)
	database.Management = config.Pool{MaxConns: 1, Timeout: time.Second}
	a := build(t, config.Config{AppURL: "http://app.localhost:8080", Database: database})
	t.Cleanup(a.managementDB.Close)
	t.Cleanup(a.redirectDB.Close)
	t.Cleanup(func() { a.accounts.Close(context.Background()) })

	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": account, "sid": account, "exp": time.Now().Add(time.Minute).Unix(),
	}).SignedString([]byte(testJWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	send := func(host, path string, session bool) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		req.Host = host
		if session {
			req.AddCookie(&http.Cookie{Name: "access_token", Value: token})
		}
		rec := httptest.NewRecorder()
		a.public.Handler.ServeHTTP(rec, req)
		return rec
	}
	const app = "app.localhost:8080"
	paths := []string{
		"/api/v1/links/" + id + "/metrics/summary",
		"/api/v1/links/" + id + "/metrics/timeseries?interval=day",
		"/api/v1/links/" + id + "/metrics/rankings",
		"/api/v1/links/" + id + "/metrics/events",
	}
	// Only the dashboard runs until the count is read again.
	redirectReads := a.redirectDB.Stat().AcquireCount()
	for _, path := range paths {
		if rec := send(app, path, true); rec.Code != http.StatusOK {
			t.Errorf("%s = %d %s, want 200", path, rec.Code, rec.Body)
		}
		if rec := send(app, path, false); rec.Code != http.StatusUnauthorized ||
			!strings.Contains(rec.Body.String(), `"unauthenticated"`) {
			t.Errorf("%s without a session = %d %s, want 401", path, rec.Code, rec.Body)
		}
		if rec := send("s.localhost:8080", path, true); rec.Code != http.StatusNotFound {
			t.Errorf("%s on the short host = %d, want 404", path, rec.Code)
		}
	}

	if got := a.redirectDB.Stat().AcquireCount(); got != redirectReads {
		t.Errorf("the dashboard took %d connections of the redirect pool", got-redirectReads)
	}

	// The one connection of the management pool is taken.
	held, err := a.managementDB.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	answers := make(chan *httptest.ResponseRecorder, len(paths))
	for _, path := range paths {
		go func() { answers <- send(app, path, true) }()
	}
	visit := send("s.localhost:8080", "/Wired77", false)
	if visit.Code != http.StatusFound || visit.Header().Get("Location") != "https://example.com/w" {
		t.Errorf("visit = %d %s", visit.Code, visit.Body)
	}
	// The dashboard requests are still waiting.
	if len(answers) != 0 {
		t.Error("a dashboard request answered before the redirect")
	}
	for range paths {
		if rec := <-answers; rec.Code != http.StatusServiceUnavailable ||
			!strings.Contains(rec.Body.String(), `"query_timeout"`) {
			t.Errorf("over the limit = %d %s, want 503", rec.Code, rec.Body)
		}
	}
}
