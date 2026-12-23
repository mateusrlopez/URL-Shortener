package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// AC-RED-01, AC-RED-02: the instance serves both routes from its database.
func TestRedirectIsWired(t *testing.T) {
	db := testkit.Postgres(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "wired01", Destination: "https://example.com/key"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "wired", Destination: "https://example.com/alias"})
	a := build(t, config.Config{Database: testDatabase(db.DSN)})
	t.Cleanup(a.redirectDB.Close)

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
