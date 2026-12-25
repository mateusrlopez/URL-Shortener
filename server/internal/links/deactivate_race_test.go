package links_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/internal/db"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/observability"
	redisplatform "github.com/mateusrlopez/URL-Shortener/server/internal/platform/redis"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
	"github.com/mateusrlopez/URL-Shortener/server/internal/redirect"
)

// blocked waits until a statement of the database waits for a lock.
func (f *fixture) blocked(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		var waiting int
		err := f.db.Pool.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			return
		}
	}
	t.Fatal("nothing waited for the open transaction")
}

func uuidOf(t *testing.T, text string) (id pgtype.UUID) {
	t.Helper()
	if err := id.Scan(text); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *fixture) begin(t *testing.T) pgx.Tx {
	t.Helper()
	tx, err := f.db.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

// AC-ALI-04: a takeover that is still open while the old link is deactivated
// keeps the claim of the new holder.
func TestDeactivationWhileTakeoverIsOpen(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	clock := f.clock()
	old := f.claim(t, "contested", "https://example.com/old", now.Add(time.Hour)).link.Id
	later := now.Add(time.Hour + ninetyDays)
	clock.set(later)

	tx := f.begin(t)
	taken, err := db.New(tx).InsertAliasLink(t.Context(), db.InsertAliasLinkParams{
		OwnerID: uuidOf(t, other), Alias: "contested", Destination: "https://example.com/new", Now: later,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.send(t, owner, http.MethodPost, "/links/"+old+"/deactivate") }()
	f.blocked(t)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rec := <-done; rec.Code != http.StatusNoContent {
		t.Fatalf("deactivate = %d %s", rec.Code, rec.Body)
	}
	if d, a := f.dates(t, taken.ID.String()); d != "" || a != "" {
		t.Errorf("new holder: deactivated %q, available %q, want neither", d, a)
	}
	if d, _ := f.dates(t, old); d != instant(&later) {
		t.Errorf("old link: deactivated %q", d)
	}
}

// AC-ALI-04, AC-ALI-05: a takeover that arrives while a deactivation is open
// waits for it, and then follows the date it leaves.
func TestTakeoverWhileDeactivationIsOpen(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		expiresIn time.Duration
		want      int
	}{
		// Past its cooldown: the deactivation does not make it longer.
		"expired long ago": {time.Hour, http.StatusCreated},
		"active":           {0, http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			clock := f.clock()
			var expiresAt time.Time
			if test.expiresIn != 0 {
				expiresAt = now.Add(test.expiresIn)
			}
			old := f.claim(t, "contested", "https://example.com/old", expiresAt).link.Id
			later := now.Add(time.Hour + ninetyDays)
			clock.set(later)

			tx := f.begin(t)
			found, err := db.New(tx).DeactivateLink(t.Context(), db.DeactivateLinkParams{
				ID: uuidOf(t, old), OwnerID: uuidOf(t, owner), Now: later, AvailableAt: later.Add(ninetyDays),
			})
			if err != nil || found != 1 {
				t.Fatal(found, err)
			}
			done := make(chan int, 1)
			go func() { done <- f.claim(t, "contested", "https://example.com/new", time.Time{}).status }()
			f.blocked(t)
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := <-done; got != test.want {
				t.Errorf("takeover = %d, want %d", got, test.want)
			}
		})
	}
}

// AC-RED-07, AC-LNK-09: a link cached by two instances stops redirecting on both
// within 5 s of the answer of the deactivation, and says it was deactivated.
func TestDeactivationStopsCachedRedirects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	server := testkit.RedisCache(t)
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: owner, Key: "cached0"})
	id := f.page(t, owner, "").Items[0].Id

	instance := func() *http.ServeMux {
		client := redisplatform.NewClient(config.Redis{Addr: server.Addr, PoolSize: 5, Timeout: time.Second})
		t.Cleanup(func() { _ = client.Close() })
		cache := redirect.NewCache(links.NewStore(f.db.Pool), client, time.Second, observability.NewMetrics(),
			config.Protection{BreakerFailures: 10, BreakerPause: time.Second, ReadLimit: 10}, discardLogger())
		mux := http.NewServeMux()
		redirect.New(cache, noVisits{}, discardLogger(), time.Now).Register(mux)
		return mux
	}
	instances := []*http.ServeMux{instance(), instance()}
	visit := func(mux *http.ServeMux) (int, string) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/cached0", nil))
		return rec.Code, rec.Body.String()
	}
	// An entry lives 5 s from the start of the read that fills it, which comes
	// after this instant.
	filling := time.Now()
	for i, mux := range instances {
		if status, _ := visit(mux); status != http.StatusFound {
			t.Fatalf("instance %d = %d", i, status)
		}
	}

	f.deactivate(t, id)
	confirmed := time.Now()
	// Without this, the test would also pass with nothing cached. A machine so
	// slow that the entry may be gone by now proves nothing either way.
	for i, mux := range instances {
		status, _ := visit(mux)
		if status != http.StatusFound && time.Since(filling) < 4*time.Second {
			t.Fatalf("instance %d = %d right after the deactivation, want the cached 302", i, status)
		}
	}
	for i, mux := range instances {
		for {
			asked := time.Since(confirmed)
			status, body := visit(mux)
			if status == http.StatusGone {
				if !strings.Contains(body, "<title>Link deactivated</title>") {
					t.Errorf("instance %d: %s", i, body)
				}
				break
			}
			if asked > 5*time.Second {
				t.Fatalf("instance %d still answers %d after %v", i, status, asked)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}
