package redirect_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/httpserver"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/observability"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/postgres"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
	"github.com/mateusrlopez/URL-Shortener/server/internal/redirect"
)

// downDatabase is a database that nothing listens for.
const downDatabase = "postgres://server:server@127.0.0.1:1/server?sslmode=disable"

// clock is the time that the handler reads.
type clock struct{ now atomic.Pointer[time.Time] }

func newClock(t time.Time) *clock {
	c := &clock{}
	c.set(t)
	return c
}

func (c *clock) set(t time.Time) { c.now.Store(&t) }
func (c *clock) read() time.Time { return *c.now.Load() }

// logBuffer collects the log, which handlers write concurrently.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

type site struct {
	url    string
	client *http.Client
	logs   *logBuffer
}

// serve runs the routes on a mux wired as the server wires them: the health
// endpoints, the redirect and the middleware.
func serve(t *testing.T, resolver redirect.Links, now func() time.Time) *site {
	t.Helper()
	return serveRecording(t, resolver, &visits{}, now)
}

// serveRecording is serve with the record of the visits of the test.
func serveRecording(t *testing.T, resolver redirect.Links, recorder redirect.Visits, now func() time.Time) *site {
	t.Helper()
	logs := &logBuffer{}
	logger := observability.NewLogger(logs, slog.LevelDebug)
	mux := http.NewServeMux()
	readiness := &httpserver.Readiness{}
	readiness.Set(true)
	httpserver.RegisterHealth(mux, readiness)
	redirect.New(resolver, recorder, logger, now).Register(mux)

	server := httptest.NewServer(httpserver.Instrument(redirect.NotFoundPage(mux, mux), logger, observability.NewMetrics()))
	t.Cleanup(server.Close)
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client.Timeout = 30 * time.Second
	return &site{url: server.URL, client: client, logs: logs}
}

// redirectPool is a pool with the settings of the server's redirect pool.
func redirectPool(t *testing.T, dsn string, size int32) *pgxpool.Pool {
	t.Helper()
	pool, err := postgres.NewPool(t.Context(), config.NewSecret(dsn),
		config.Pool{MaxConns: size, Timeout: 500 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type response struct {
	status int
	header http.Header
	body   string
}

func (s *site) do(t *testing.T, method, path string) response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, s.url+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	res.Header.Del("Date")
	return response{res.StatusCode, res.Header, string(body)}
}

// get requests path with GET, checks that HEAD answers the same without a body
// (AC-RED-10), and returns the answer to GET.
func (s *site) get(t *testing.T, path string) response {
	t.Helper()
	got := s.do(t, http.MethodGet, path)
	head := s.do(t, http.MethodHead, path)
	if head.status != got.status || head.body != "" {
		t.Errorf("HEAD %s = %d with %d bytes, want %d without a body", path, head.status, len(head.body), got.status)
	}
	for _, name := range []string{"Location", "Cache-Control", "Content-Type", "Content-Length"} {
		if head.header.Get(name) != got.header.Get(name) {
			t.Errorf("HEAD %s: %s = %q, GET has %q", path, name, head.header.Get(name), got.header.Get(name))
		}
	}
	return got
}

// expect checks the answer of GET and HEAD. A 302 goes to want, and any other
// status is a page whose title is want.
func (s *site) expect(t *testing.T, path string, status int, want string) {
	t.Helper()
	got := s.get(t, path)
	if got.status != status {
		t.Errorf("GET %s = %d, want %d", path, got.status, status)
		return
	}
	if cache := got.header.Get("Cache-Control"); cache != "no-store" {
		t.Errorf("GET %s: Cache-Control = %q, want no-store", path, cache)
	}
	if status == http.StatusFound {
		if location := got.header["Location"]; len(location) != 1 || location[0] != want {
			t.Errorf("GET %s: Location = %q, want %q", path, location, want)
		}
		if got.body != "" {
			t.Errorf("GET %s: a redirect has the body %q", path, got.body)
		}
		return
	}
	if contentType := got.header.Get("Content-Type"); contentType != "text/html; charset=utf-8" {
		t.Errorf("GET %s: Content-Type = %q, want HTML", path, contentType)
	}
	if !strings.Contains(got.body, "<title>"+want+"</title>") {
		t.Errorf("GET %s: body = %q, want the page %q", path, got.body, want)
	}
	// Self-contained but for the font, which NGINX serves on the same domain.
	body := strings.Replace(got.body, "url(/assets/figtree.woff2)", "", 1)
	for _, external := range []string{"src=", "//", "@import", "url("} {
		if strings.Contains(body, external) {
			t.Errorf("GET %s: the page has %q", path, external)
		}
	}
}

const (
	notFound    = "Link not found"
	expired     = "Link expired"
	deactivated = "Link deactivated"
	unavailable = "Temporarily unavailable"
)

// The criteria for both kinds of address: /{key} and /a/{alias}.
func TestLinkStates(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	now := time.Date(2030, 6, 15, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time {
		moment := now.Add(d)
		return &moment
	}
	const to = "https://example.com/to"

	states := []struct {
		name                     string
		expiresAt, deactivatedAt *time.Time
		status                   int
		want                     string
	}{
		{"active", nil, nil, http.StatusFound, to},
		{"not-yet", at(time.Microsecond), nil, http.StatusFound, to},
		// AC-RED-08: expired at that exact instant, and after it.
		{"instant", at(0), nil, http.StatusGone, expired},
		{"expired", at(-time.Hour), nil, http.StatusGone, expired},
		{"off", nil, at(-time.Hour), http.StatusGone, deactivated},
		{"off-early", at(time.Hour), at(-time.Hour), http.StatusGone, deactivated},
		// AC-RED-06: both happened, and the first one counts.
		{"off-first", at(-time.Hour), at(-2 * time.Hour), http.StatusGone, deactivated},
		{"off-last", at(-2 * time.Hour), at(-time.Hour), http.StatusGone, expired},
		{"off-same", at(-time.Hour), at(-time.Hour), http.StatusGone, expired},
	}
	for i, state := range states {
		linkstest.Insert(t, db.Pool, linkstest.Link{
			Key: "state0" + string(rune('A'+i)), Destination: to,
			ExpiresAt: state.expiresAt, DeactivatedAt: state.deactivatedAt,
		})
		linkstest.Insert(t, db.Pool, linkstest.Link{
			Alias: "state-" + state.name, Destination: to,
			ExpiresAt: state.expiresAt, DeactivatedAt: state.deactivatedAt,
		})
	}
	s := serve(t, links.NewStore(redirectPool(t, db.DSN, 4)), newClock(now).read)

	// AC-RED-01, AC-RED-02, AC-RED-05, AC-RED-06, AC-RED-08, AC-RED-10.
	for i, state := range states {
		s.expect(t, "/state0"+string(rune('A'+i)), state.status, state.want)
		s.expect(t, "/a/state-"+state.name, state.status, state.want)
	}

	t.Run("AC-RED-04 unknown", func(t *testing.T) {
		s.expect(t, "/unknown", http.StatusNotFound, notFound)
		s.expect(t, "/a/unknown", http.StatusNotFound, notFound)
		// A key is not an alias, and an alias is not a key.
		s.expect(t, "/a/state0A", http.StatusNotFound, notFound)
		linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "onlyone"})
		s.expect(t, "/onlyone", http.StatusNotFound, notFound)
		s.expect(t, "/a/onlyone", http.StatusFound, "https://example.com/")
	})
}

// The expiration is compared with the clock at the moment of answering, not
// with the time at which the request arrived or the link was read.
func TestExpirationIsCheckedAfterTheRead(t *testing.T) {
	t.Parallel()
	expiresAt := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	now := newClock(expiresAt.Add(-time.Second))
	s := serve(t, resolver(func(context.Context) (links.Target, error) {
		// The link expires while it is being read.
		now.set(expiresAt)
		return links.Target{Destination: "https://example.com/", ExpiresAt: &expiresAt}, nil
	}), now.read)

	if got := s.do(t, http.MethodGet, "/abcdefg"); got.status != http.StatusGone {
		t.Errorf("status = %d, want 410", got.status)
	}
}

// A whole resolution is bounded, however many steps it takes, so that the 503
// arrives before NGINX gives up on the instance.
func TestResolutionIsBounded(t *testing.T) {
	t.Parallel()
	s := serve(t, resolver(func(ctx context.Context) (links.Target, error) {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 1500*time.Millisecond {
			t.Errorf("the resolution has a deadline = %v, %s away; want at most 1.5 s", ok, time.Until(deadline))
		}
		return links.Target{}, links.ErrNotFound
	}), time.Now)

	for _, path := range []string{"/abcdefg", "/a/my-alias"} {
		s.do(t, http.MethodGet, path)
	}
}

// resolver stands for the links module where a test needs a state that a real
// database does not produce on demand.
type resolver func(context.Context) (links.Target, error)

func (r resolver) ResolveKey(ctx context.Context, _ string) (links.Target, error)   { return r(ctx) }
func (r resolver) ResolveAlias(ctx context.Context, _ string) (links.Target, error) { return r(ctx) }

func TestCaseSensitivity(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "AbCdEf1", Destination: "https://example.com/upper"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "abcdef1", Destination: "https://example.com/lower"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "my-alias", Destination: "https://example.com/alias"})
	s := serve(t, links.NewStore(redirectPool(t, db.DSN, 4)), time.Now)

	t.Run("AC-RED-03 keys", func(t *testing.T) {
		s.expect(t, "/AbCdEf1", http.StatusFound, "https://example.com/upper")
		s.expect(t, "/abcdef1", http.StatusFound, "https://example.com/lower")
		s.expect(t, "/ABCDEF1", http.StatusNotFound, notFound)
	})
	t.Run("AC-RED-02 aliases", func(t *testing.T) {
		for _, alias := range []string{"my-alias", "MY-ALIAS", "My-Alias"} {
			s.expect(t, "/a/"+alias, http.StatusFound, "https://example.com/alias")
		}
	})
}

func TestDestinationComesBackByteForByte(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	const base = "https://example.com/"
	destinations := []string{
		base + "a b",
		base + "%20%2F%3f?q=%C3%A9&r=a+b",
		base + "path/../up/./here//twice",
		base + "?a=1&b=2;c=3#frag/ment?x",
		base + "café/日本語/🙂?q=ação#é",
		base + `<>"'{}|\^` + "`",
		"HTTP://User:Pw@EXAMPLE.com:80",
		"https://[2001:db8::1]:8443/x",
		"https://xn--bcher-kva.example/",
		base + strings.Repeat("a", 2048-len(base)),
		base + strings.Repeat("é", 2048-len(base)),
	}
	for i, destination := range destinations {
		linkstest.Insert(t, db.Pool, linkstest.Link{Key: "bytes0" + string(rune('A'+i)), Destination: destination})
	}
	s := serve(t, links.NewStore(redirectPool(t, db.DSN, 4)), time.Now)

	// AC-RED-01.
	for i, destination := range destinations {
		s.expect(t, "/bytes0"+string(rune('A'+i)), http.StatusFound, destination)
	}
}

// A stored value with a control character is never sent: no header can be
// injected, and no changed destination is served.
func TestDestinationThatCannotBeAHeader(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	destinations := []string{
		"https://example.com/\r\nSet-Cookie: a=b",
		"https://example.com/\nX-Injected: 1",
		"https://example.com/\r",
		"https://example.com/\t",
		"https://example.com/\x7f",
		"https://example.com/ ",
	}
	for i, destination := range destinations {
		linkstest.Insert(t, db.Pool, linkstest.Link{Key: "inject" + string(rune('A'+i)), Destination: destination})
	}
	s := serve(t, links.NewStore(redirectPool(t, db.DSN, 4)), time.Now)

	for i := range destinations {
		path := "/inject" + string(rune('A'+i))
		s.expect(t, path, http.StatusServiceUnavailable, unavailable)
		got := s.get(t, path)
		for _, name := range []string{"Location", "Set-Cookie", "X-Injected"} {
			if value := got.header.Get(name); value != "" {
				t.Errorf("GET %s: %s = %q", path, name, value)
			}
		}
	}
	if strings.Contains(s.logs.String(), "example.com") {
		t.Errorf("the log has a destination:\n%s", s.logs)
	}
}

// The database is down, so a 404 proves that nothing was read.
func TestAddressesThatCannotExist(t *testing.T) {
	t.Parallel()
	s := serve(t, links.NewStore(redirectPool(t, downDatabase, 2)), time.Now)

	for _, path := range []string{
		"/abc123", "/abc12345", "/abc-123", "/abc_123", "/abc%20123", "/abc%00123",
		"/abc%2F123", "/abc%c3%a9", "/favicon.ico", "/robots.txt", "/a",
		"/a/ab", "/a/" + strings.Repeat("a", 33), "/a/under_score", "/a/dot.dot",
		"/a/a%2Fb", "/a/%E2%84%AAey", "/a/abc%00",
	} {
		s.expect(t, path, http.StatusNotFound, notFound)
	}
}

// What a trailing slash, more segments and an empty segment do.
func TestPathsOutsideTheRoutes(t *testing.T) {
	t.Parallel()
	s := serve(t, links.NewStore(redirectPool(t, downDatabase, 2)), time.Now)

	// The page of an unknown link (AC-RED-04).
	for _, path := range []string{"/", "/a/", "/abcdefg/", "/a/my-alias/", "/abcdefg/x", "/a/my-alias/x", "/b/abc"} {
		s.expect(t, path, http.StatusNotFound, notFound)
	}
	// An empty segment: mux redirects to the clean path, on the same host.
	for path, clean := range map[string]string{
		"//abcdefg": "/abcdefg", "/a//my-alias": "/a/my-alias", "///example.com": "/example.com",
		// Even when the clean path has no route.
		"//abc/def": "/abc/def", "/x/../y/z": "/y/z", "//api/none": "/api/none",
	} {
		got := s.do(t, http.MethodGet, path)
		if got.status/100 != 3 || got.header.Get("Location") != clean {
			t.Errorf("GET %s = %d to %q, want a redirect to %q", path, got.status, got.header.Get("Location"), clean)
		}
	}
}

// The routes of the redirect take nothing from the other routes of the mux.
func TestOtherPathsAnswerAsBefore(t *testing.T) {
	t.Parallel()
	s := serve(t, links.NewStore(redirectPool(t, downDatabase, 2)), time.Now)
	before := http.NewServeMux()
	readiness := &httpserver.Readiness{}
	readiness.Set(true)
	httpserver.RegisterHealth(before, readiness)

	methods := []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
	for _, path := range []string{
		"/healthz", "/readyz", "/metrics", "/api", "/api/", "/api/v1", "/api/v1/links", "/api/none",
	} {
		for _, method := range methods {
			want := httptest.NewRecorder()
			before.ServeHTTP(want, httptest.NewRequest(method, path, nil))
			got := s.do(t, method, path)
			wantBody := want.Body.String()
			if method == http.MethodHead {
				wantBody = ""
			}
			if got.status != want.Code || got.body != wantBody || got.header.Get("Allow") != want.Header().Get("Allow") {
				t.Errorf("%s %s = %d %q, want %d %q", method, path, got.status, got.body, want.Code, wantBody)
			}
		}
	}
}

// The API routes of other modules, of every shape, can share the mux.
func TestRoutesCoexistWithTheAPI(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	httpserver.RegisterHealth(mux, &httpserver.Readiness{})
	redirect.New(nil, nil, slog.New(slog.DiscardHandler), time.Now).Register(mux)
	// Panics on a conflict.
	for _, pattern := range []string{
		"POST /api/v1/auth/signup", "GET /api/v1/links", "GET /api/v1/links/{id}",
		"DELETE /api/v1/links/{id}", "GET /api/v1/{rest...}", "/api/",
	} {
		mux.Handle(pattern, http.NotFoundHandler())
	}
}

// expect503 checks that the answer arrives before NGINX gives up on the
// instance, which it does after 2 s.
func (s *site) expect503(t *testing.T, path string) {
	t.Helper()
	start := time.Now()
	got := s.do(t, http.MethodGet, path)
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Errorf("GET %s answered after %s, want under 2 s", path, elapsed)
	}
	if got.status != http.StatusServiceUnavailable || got.header.Get("Cache-Control") != "no-store" ||
		!strings.Contains(got.body, unavailable) {
		t.Errorf("GET %s = %d, want the 503 page", path, got.status)
	}
}

// recover waits until the redirect works again. The first calls after a restart
// may fail, while the pool drops the connections that the stop ended.
func (s *site) recover(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		got := s.do(t, http.MethodGet, path)
		if got.status == http.StatusFound {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s = %d, never 302 again", path, got.status)
		}
	}
}

func TestDatabaseDownAndBack(t *testing.T) {
	t.Parallel()
	db := testkit.DedicatedPostgres(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "outage1"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "outage"})
	s := serve(t, links.NewStore(redirectPool(t, db.DSN, 2)), time.Now)
	paths := []string{"/outage1", "/a/outage"}
	for _, path := range paths {
		s.expect(t, path, http.StatusFound, "https://example.com/")
	}

	db.Pause(t)
	// More than once: the first answer drops the connections that were open.
	for range 2 {
		for _, path := range paths {
			s.expect503(t, path)
		}
	}
	db.Resume(t)
	s.recover(t, paths[0])

	db.Stop(t)
	for _, path := range paths {
		s.expect503(t, path)
	}
	db.Start(t)
	for _, path := range paths {
		s.recover(t, path)
	}

	// Neither the address nor the destination reaches the log.
	for _, secret := range []string{"outage1", "a/outage", "example.com"} {
		if strings.Contains(s.logs.String(), secret) {
			t.Errorf("the log has %q:\n%s", secret, s.logs)
		}
	}
}

func TestFullPool(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "fullone"})
	pool := redirectPool(t, db.DSN, 1)
	s := serve(t, links.NewStore(pool), time.Now)

	held, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s.expect503(t, "/fullone")
	held.Release()
	s.expect(t, "/fullone", http.StatusFound, "https://example.com/")
}

func TestQueryOverTheLimit(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "slowone"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "slow"})
	s := serve(t, links.NewStore(redirectPool(t, db.DSN, 2)), time.Now)

	lock, err := db.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(context.Background()) }()
	if _, err := lock.Exec(t.Context(), "LOCK TABLE links IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	s.expect503(t, "/slowone")
	s.expect503(t, "/a/slow")
	if err := lock.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.expect(t, "/slowone", http.StatusFound, "https://example.com/")
	s.expect(t, "/a/slow", http.StatusFound, "https://example.com/")
}

func TestClientThatLeavesIsNotAServerError(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	s := serve(t, resolver(func(ctx context.Context) (links.Target, error) {
		close(entered)
		<-ctx.Done()
		return links.Target{}, ctx.Err()
	}), time.Now)

	conn, err := net.Dial("tcp", strings.TrimPrefix(s.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET /leaving HTTP/1.1\r\nHost: test\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	<-entered
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}

	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(s.logs.String(), `"msg":"request"`); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the request did not end")
		}
	}
	logs := s.logs.String()
	if strings.Contains(logs, `"level":"ERROR"`) || !strings.Contains(logs, `"status":499`) {
		t.Errorf("log of a client that left:\n%s", logs)
	}
}
