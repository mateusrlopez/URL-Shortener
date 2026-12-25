package eventlist

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
)

const (
	limit = time.Second

	timeoutBody = "{\"code\":\"query_timeout\",\"status\":503,\"title\":\"Service Unavailable\"}\n"
)

var views = []string{"/metrics/events"}

func wantTimeout(t *testing.T, name string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != timeoutBody ||
		rec.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("%s = %d %s, want 503 query_timeout", name, rec.Code, rec.Body)
	}
}

// block locks a table against reads until the returned release.
func (f *fixture) block(t *testing.T, table string) (release func()) {
	t.Helper()
	tx, err := f.db.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	release = func() { _ = tx.Rollback(context.Background()) }
	t.Cleanup(release)
	if _, err := tx.Exec(t.Context(), "LOCK TABLE "+table+" IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	return release
}

// quiet fails if the log quotes a value of the link.
func (f *fixture) quiet(t *testing.T) {
	t.Helper()
	for _, value := range []string{"Limited", "example.com", "203.0.113", "referrer.test", "testkit"} {
		if strings.Contains(f.log.String(), value) {
			t.Errorf("the log quotes %q: %s", value, f.log)
		}
	}
}

// visited is a link with a visit that has a full IP and a referrer, which the
// log must not quote.
func (f *fixture) visited(t *testing.T) string {
	t.Helper()
	id := f.link(t, owner, "Limited")
	f.insert(t, id, store.Event{
		At: start, IP: netip.MustParseAddr("203.0.113.7"), Referrer: "https://referrer.test/private",
	})
	return id
}

// AC-DSH-06: a statement that PostgreSQL cancels is 503, that of the owner
// check too.
func TestStatementOverTheLimit(t *testing.T) {
	t.Parallel()
	base := newFixture(t)
	id := base.visited(t)
	f := serve(t, base.db, limited(t, base.db.DSN, 2, limit))

	for _, table := range []string{"access_events", "links"} {
		release := f.block(t, table)
		wantTimeout(t, table, f.send(t, owner, id+views[0]))
		release()
	}
	if !strings.Contains(f.log.String(), "SQLSTATE 57014") {
		t.Errorf("no statement was canceled: %s", f.log)
	}
	f.quiet(t)
}

// AC-DSH-06: a wait for a connection that runs out is 503.
func TestNoFreeConnection(t *testing.T) {
	t.Parallel()
	base := newFixture(t)
	id := base.visited(t)
	pool := limited(t, base.db.DSN, 1, limit)
	f := serve(t, base.db, pool)

	held, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	for _, view := range views {
		wantTimeout(t, view, f.send(t, owner, id+view))
	}
	f.quiet(t)
}

// AC-DSH-06: a server that stops answering makes the client give up, which is
// 503 as well.
func TestSilentServer(t *testing.T) {
	t.Parallel()
	base := newFixture(t)
	id := base.visited(t)

	dsn, err := url.Parse(base.db.DSN)
	if err != nil {
		t.Fatal(err)
	}
	var silent atomic.Bool
	dsn.Host = proxy(t, dsn.Host, &silent)
	pool := limited(t, dsn.String(), 1, limit)
	f := serve(t, base.db, pool)

	for _, view := range views {
		silent.Store(false)
		if rec := f.send(t, owner, id+view); rec.Code != http.StatusOK {
			t.Fatalf("%s through the proxy = %d %s", view, rec.Code, rec.Body)
		}
		silent.Store(true)
		wantTimeout(t, view, f.send(t, owner, id+view))
	}
	f.quiet(t)
}

// proxy forwards to server, and drops what the server says while silent.
func proxy(t *testing.T, server string, silent *atomic.Bool) string {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			upstream, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", server)
			if err != nil {
				_ = client.Close()
				continue
			}
			go func() {
				_, _ = io.Copy(upstream, client)
				_ = upstream.Close()
			}()
			go func() {
				defer func() { _ = client.Close() }()
				buffer := make([]byte, 32<<10)
				for {
					n, err := upstream.Read(buffer)
					if n > 0 && !silent.Load() {
						if _, err := client.Write(buffer[:n]); err != nil {
							return
						}
					}
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	return listener.Addr().String()
}

// A request that its client left is recorded as 499, never as a timeout.
func TestAbandonedRequest(t *testing.T) {
	t.Parallel()
	base := newFixture(t)
	id := base.link(t, owner, "Limited")
	f := serve(t, base.db, limited(t, base.db.DSN, 2, time.Minute))

	for table, view := range map[string]string{"links": views[0], "access_events": views[0]} {
		release := f.block(t, table)
		ctx, cancel := context.WithCancel(t.Context())
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/links/"+id+view, nil)
		req.Host = host
		req.Header.Set(accountHeader, owner)
		rec := httptest.NewRecorder()
		timer := time.AfterFunc(limit, cancel)
		f.mux.ServeHTTP(rec, req)
		timer.Stop()
		cancel()
		release()
		if rec.Code != 499 || rec.Body.Len() != 0 {
			t.Errorf("%s = %d %s, want 499", table, rec.Code, rec.Body)
		}
	}
	if f.log.String() != "" {
		t.Errorf("log = %s, want nothing", f.log)
	}
}

// Any other failure of the database is 500, as in the other modules.
func TestOtherFailure(t *testing.T) {
	t.Parallel()
	base := newFixture(t)
	id := base.visited(t)

	for table, blocked := range map[string][]string{"access_events": views} {
		if _, err := base.db.Pool.Exec(t.Context(), "ALTER TABLE "+table+" RENAME TO gone_"+table); err != nil {
			t.Fatal(err)
		}
		for _, view := range blocked {
			rec := base.send(t, owner, id+view)
			if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"internal_error"`) {
				t.Errorf("%s = %d %s, want 500", view, rec.Code, rec.Body)
			}
		}
	}
	base.quiet(t)
}
