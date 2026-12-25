package breakdown

import (
	"context"
	"encoding/json"
	"net/http"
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
