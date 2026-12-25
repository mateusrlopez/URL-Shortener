package breakdown

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const limit = time.Second

func mustUnmarshal(t *testing.T, body string, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), into); err != nil {
		t.Fatal(err)
	}
}

// AC-DSH-06: a statement over its time limit, that of the owner check or of the
// rankings, and a wait for a connection that runs out, are 503 query_timeout.
// The log quotes no value.
func TestOverTheLimit(t *testing.T) {
	t.Parallel()
	base := newFixture(t)
	id := base.link(t, owner, "Limited")
	base.visit(t, id, time.Now(), 1, all(ptr("secret.example")))
	pool := limited(t, base.db.DSN, 1, limit)
	f := serve(t, base.db, pool)

	wantTimeout := func(name string) {
		t.Helper()
		rec := f.send(t, owner, id+"/metrics/rankings")
		want := "{\"code\":\"query_timeout\",\"status\":503,\"title\":\"Service Unavailable\"}\n"
		if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != want ||
			rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s = %d %s, want 503 query_timeout", name, rec.Code, rec.Body)
		}
	}

	for _, table := range []string{"links", "access_events"} {
		tx, err := f.db.Pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
		if _, err := tx.Exec(t.Context(), "LOCK TABLE "+table+" IN ACCESS EXCLUSIVE MODE"); err != nil {
			t.Fatal(err)
		}
		wantTimeout("locked " + table)
		if err := tx.Rollback(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	held, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wantTimeout("no free connection")
	held.Release()

	if !strings.Contains(f.log.String(), "SQLSTATE 57014") {
		t.Errorf("no statement was canceled: %s", f.log)
	}
	for _, value := range []string{"Limited", "secret.example", "example.com", "203.0.113", "testkit"} {
		if strings.Contains(f.log.String(), value) {
			t.Errorf("the log quotes %q: %s", value, f.log)
		}
	}
}

// AC-DSH-06: the read of the view ends with the context of the request, so that
// the limit of the whole request covers it too. The deadline here is that
// limit, shorter than the one of a statement.
func TestReadEndsWithTheRequest(t *testing.T) {
	t.Parallel()
	base := newFixture(t)
	id := base.link(t, owner, "Limited")
	f := serve(t, base.db, limited(t, base.db.DSN, 1, 20*time.Second))

	tx, err := f.db.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(t.Context(), "LOCK TABLE access_events IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/links/"+id+"/metrics/rankings", nil)
	req.Host = host
	req.Header.Set(accountHeader, owner)
	rec := httptest.NewRecorder()
	start := time.Now()
	f.mux.ServeHTTP(rec, req)

	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("answered after %s, want at the end of the request", took)
	}
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"query_timeout"`) {
		t.Errorf("answer = %d %s, want 503 query_timeout", rec.Code, rec.Body)
	}
	// The owner check passed: it is the read that was cut.
	if !strings.Contains(f.log.String(), `step="read the rankings"`) {
		t.Errorf("the read was not reached: %s", f.log)
	}
}
