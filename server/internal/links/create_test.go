package links_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
	"github.com/mateusrlopez/URL-Shortener/server/internal/redirect"
)

const (
	appURL   = "http://app.localhost:8140"
	shortURL = "http://s.localhost:8140"
	owner    = "0190b3c4-0000-7000-8000-000000000001"
)

// now is the time the module reads in the tests.
var now = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

// accounts stands for the identity module, which cmd/server tests for real.
type accounts struct {
	anonymous bool
	verified  bool
	err       error
	// verifications counts the calls of EmailVerified.
	verifications atomic.Int64
}

type accountKey struct{}

// accountHeader, in a test request, names another account than owner.
const accountHeader = "Test-Account"

func (a *accounts) RequireAccount(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.anonymous {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var id pgtype.UUID
		_ = id.Scan(owner)
		if other := r.Header.Get(accountHeader); other != "" {
			_ = id.Scan(other)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), accountKey{}, id)))
	})
}

func (a *accounts) AccountID(ctx context.Context) (pgtype.UUID, bool) {
	id, ok := ctx.Value(accountKey{}).(pgtype.UUID)
	return id, ok
}

func (a *accounts) EmailVerified(context.Context, pgtype.UUID) (bool, error) {
	a.verifications.Add(1)
	return a.verified, a.err
}

type noVisits struct{}

func (noVisits) Record(links.ID, string, string, string) {}

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type fixture struct {
	db       testkit.DB
	module   *links.Module
	accounts *accounts
	mux      *http.ServeMux
	// short serves the redirect over the network, so that Location is what a
	// client receives.
	short *httptest.Server
	log   *logBuffer
}

const testBlocklist = `# Fictitious domains.
blocked.example
BÜCHER.example.
192.0.2.7
[2001:db8::7]
`

func newFixture(t *testing.T) *fixture {
	t.Helper()
	// A limit that these tests do not reach.
	return newFixtureWith(t, newLimiter(t, testkit.RedisState(t).Addr, "10000", "1h"))
}

func newFixtureWith(t *testing.T, limiter links.Limiter) *fixture {
	t.Helper()
	f := &fixture{
		db:       testkit.Postgres(t),
		accounts: &accounts{verified: true},
		mux:      http.NewServeMux(),
		log:      &logBuffer{},
	}
	blocklist, err := links.LoadBlocklist(writeBlocklist(t, testBlocklist))
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(f.log, nil))
	f.module, err = links.Register(f.mux, f.db.Pool, logger, f.accounts,
		limiter, links.Settings{AppURL: appURL, ShortURL: shortURL, Blocklist: blocklist})
	if err != nil {
		t.Fatal(err)
	}
	f.module.SetClock(func() time.Time { return now })

	f.serveRedirects(t, func() time.Time { return now })
	return f
}

// serveRedirects starts the redirect of the fixture with a clock.
func (f *fixture) serveRedirects(t *testing.T, clock func() time.Time) {
	t.Helper()
	redirects := http.NewServeMux()
	redirect.New(links.NewStore(f.db.Pool), noVisits{}, slog.New(slog.NewTextHandler(f.log, nil)), clock).Register(redirects)
	f.short = httptest.NewServer(redirects)
	t.Cleanup(f.short.Close)
}

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

type answer struct {
	status int
	link   links.Link
	code   string
	// fields maps each refused field to its code.
	fields map[string]string
}

func (f *fixture) request(t *testing.T, method, host, path, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	req.Host = host
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	return rec
}

func (f *fixture) post(t *testing.T, body string) answer {
	t.Helper()
	rec := f.request(t, http.MethodPost, "app.localhost:8140", "/api/v1/links", "application/json", body)
	a := answer{status: rec.Code, fields: map[string]string{}}
	switch {
	case rec.Code == http.StatusCreated:
		if got := rec.Header().Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &a.link); err != nil {
			t.Fatalf("body: %v", err)
		}
	case rec.Header().Get("Content-Type") == "application/problem+json":
		var p struct {
			Code   string
			Errors []struct{ Field, Code string }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatalf("body: %v", err)
		}
		a.code = p.Code
		for _, e := range p.Errors {
			a.fields[e.Field] = e.Code
		}
	}
	return a
}

// create asks for a link to destination, written in JSON as a client would.
func (f *fixture) create(t *testing.T, destination string) answer {
	t.Helper()
	body, err := json.Marshal(map[string]string{"destination": destination})
	if err != nil {
		t.Fatal(err)
	}
	return f.post(t, string(body))
}

func (f *fixture) count(t *testing.T) (n int) {
	t.Helper()
	if err := f.db.Pool.QueryRow(t.Context(), "SELECT count(*) FROM links").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// location is what the redirect sends for a path: a key, or a/ and an alias.
func (f *fixture) location(t *testing.T, key string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.short.URL+"/"+key, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Not a client, which would parse Location and refuse some that a browser
	// opens.
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode, res.Header.Get("Location")
}

// longDestination has length characters, many of them outside ASCII.
func longDestination(length int) string {
	const start = "https://example.com/"
	n := length - len(start)
	return start + strings.Repeat("é", n/2) + strings.Repeat("😀", n-n/2)
}

// AC-LNK-04: what is accepted is stored, returned and redirected to exactly as
// it was sent.
func TestAcceptedDestinations(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, destination := range []string{
		"https://example.com",
		"http://example.com/a/b?q=1&r=%20#top",
		"HTTPS://EXAMPLE.com/Path",
		"https://example.com:65535/",
		"https://example.com:/",
		"https://user:secret@example.com/",
		"https://s.localhost@ok.example/",
		"https://example.com./",
		"https://münchen.example/straße?q=日本",
		"https://xn--mnchen-3ya.example/",
		"https://%EF%BD%85xample.com/",
		"https://ex_ample-.com/",
		"https://example.com/inner space",
		`https://example.com/back\slash?\#\`,
		"https://example.com/100%",
		"https://example.com/%zz?%",
		"https://example.com/<a>\"{}|^`",
		"https://example.com/\u00a0middle\u3000kept",
		"http://192.0.2.1/",
		"http://[2001:db8::1]:8080/",
		// Domains that only end in the same letters as a refused one.
		"https://notblocked.example/",
		"https://blocked.example.org/",
		"https://blocked-example/",
		"https://xs.localhost/",
		"https://myapp.localhost/",
		"https://localhost/",
		"https://s.localhost.example/",
		"https://ok.example/?u=https://blocked.example/",
		"https://ok.example#@s.localhost",
		"https://ok.example?@s.localhost",
		longDestination(2048),
	} {
		got := f.create(t, destination)
		if got.status != http.StatusCreated {
			t.Errorf("%q: %d %v, want 201", destination, got.status, got.fields)
			continue
		}
		if got.link.Destination != destination {
			t.Errorf("returned %q, want %q", got.link.Destination, destination)
		}
		var stored string
		err := f.db.Pool.QueryRow(t.Context(), "SELECT destination FROM links WHERE key = $1", got.link.Key).Scan(&stored)
		if err != nil || stored != destination {
			t.Errorf("stored %q, %v; want %q", stored, err, destination)
		}
		if status, location := f.location(t, *got.link.Key); status != http.StatusFound || location != destination {
			t.Errorf("redirect = %d %q, want 302 %q", status, location, destination)
		}
	}
}

// AC-LNK-04, AC-LNK-05, AC-LNK-06: refused destinations, stored never.
func TestRefusedDestinations(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const (
		required = "required"
		format   = "invalid_format"
		tooLong  = "too_long"
		own      = "own_domain"
		blocked  = "blocked_domain"
	)
	tests := []struct{ destination, code string }{
		{"", required},
		{longDestination(2049), tooLong},

		// Control characters, and spaces at the ends.
		{"https://example.com/\x00", format},
		{"https://example.com/a\tb", format},
		{"https://example.com/a\r\nSet-Cookie: x", format},
		{"https://exa\nmple.com/", format},
		{"https://example.com/\x1b", format},
		{"https://example.com/\x7f", format},
		{"https://example.com/\u0085", format},
		{"https://example.com/\ufffd", format},
		{" https://example.com/", format},
		{"https://example.com/ ", format},
		{"\u00a0https://example.com/", format},
		{"https://example.com/\u3000", format},
		{"   ", format},

		// Other schemes and relative addresses.
		{"ftp://example.com/", format},
		{"javascript://example.com/%0Aalert(1)", format},
		{"javascript:alert(1)", format},
		{"data:text/plain,x", format},
		{"mailto:someone@example.com", format},
		{"file:///etc/passwd", format},
		{"ws://example.com/", format},
		{"httpss://example.com/", format},
		{"example.com", format},
		{"/path", format},
		{"//example.com/", format},
		{"https:example.com", format},
		{"https:/example.com", format},
		{"https//example.com", format},

		// An empty host, which a browser may fill from what follows.
		{"https://", format},
		{"https:///s.localhost/", format},
		{"https:////s.localhost/", format},
		{`https:/\s.localhost/`, format},
		{`https:\\s.localhost/`, format},
		{`https://\s.localhost/`, format},
		{"https://:80/", format},
		{"https://@/", format},
		{"https://user@:80/", format},
		{"https://?q", format},
		{"https://#f", format},
		{"https://./", format},
		{"https://\u00ad/", format},
		{"https://xn--/", format},

		// A backslash ends the host for a browser.
		{`https://s.localhost\@ok.example/`, format},
		{`https://ok.example\@s.localhost/`, format},
		{`https://s.localhost\.ok.example/`, format},
		{`https://example.com\path`, format},

		// Hosts that cannot be compared.
		{"https://%73.localhost/", format},
		{"https://example.com%25/", format},
		{"https://%FF.example/", format},
		{"https://xn--a.example/", format},
		{"https://xn--s-.localhost/", format},
		{"https://xn--localhost-/", format},
		{"https://s.localhost／x.example/", format},
		{"https://ok.example＠s.localhost/", format},
		{"https://％73.localhost/", format},
		{"https://a b.example/", format},
		{"https://\u200d.example/", format},
		{"https://ex|ample.com/", format},
		{"https://example.com:99999/", format},
		{"https://example.com:x/", format},
		{"https://a:b:c/", format},
		{"https://[2001:db8::1", format},
		{"https://[fe80::1%25eth0]/", format},
		{"https://[192.0.2.1]/", format},
		{"https://::1/", format},
		{"https://999.0.0.1/", format},
		{"https://example.1/", format},

		// The shortener's own domains, however written (AC-LNK-05).
		{"https://app.localhost/", own},
		{"http://s.localhost:8140/abc1234", own},
		{"http://s.localhost:1/", own},
		{"https://deep.sub.s.localhost/", own},
		{"https://S.LocalHost/", own},
		{"HtTp://APP.LOCALHOST/", own},
		{"https://s.localhost./", own},
		{"https://s.localhost../", own},
		{"https://.s.localhost/", own},
		{"https://ｓ.localhost/", own},
		{"https://s。localhost/", own},
		{"https://s．ｌｏｃａｌｈｏｓｔ/", own},
		{"https://ⓢ.localhost/", own},
		{"https://s.local\u00adhost/", own},
		{"https://%EF%BD%93.localhost/", own},
		{"https://ok.example@s.localhost/", own},
		{"https://a@b@s.localhost/", own},
		{"https://ok.example:443@s.localhost/", own},

		// The blocklist (AC-LNK-06).
		{"https://blocked.example/", blocked},
		{"https://www.blocked.example/x", blocked},
		{"https://BLOCKED.Example:8443/", blocked},
		{"https://blocked.example./", blocked},
		{"https://ｂlocked.example/", blocked},
		{"https://%EF%BD%82locked.example/", blocked},
		{"https://ok.example@blocked.example/", blocked},
		{"https://bücher.example/", blocked},
		{"https://BÜCHER.example/", blocked},
		{"https://bu\u0308cher.example/", blocked},
		{"https://xn--bcher-kva.example/", blocked},
		{"https://XN--BCHER-KVA.example/", blocked},
		{"http://192.0.2.7/", blocked},
		{"http://192.0.2.7./", blocked},
		{"http://3221225991/", blocked},
		{"http://0xC0.0.2.7/", blocked},
		{"http://0300.0.2.7/", blocked},
		{"http://192.0.519/", blocked},
		{"http://１９２.０.２.７/", blocked},
		{"http://[2001:db8::7]/", blocked},
		{"http://[2001:0DB8:0000::0007]:80/", blocked},
	}
	for _, test := range tests {
		got := f.create(t, test.destination)
		if got.status != http.StatusUnprocessableEntity || got.code != "validation_failed" ||
			len(got.fields) != 1 || got.fields["destination"] != test.code {
			t.Errorf("%q: %d %s %v, want 422 %s", test.destination, got.status, got.code, got.fields, test.code)
		}
	}
	if n := f.count(t); n != 0 {
		t.Errorf("links stored = %d, want 0", n)
	}
}

// AC-LNK-04: whatever character is added to a destination, an accepted one can
// be sent in Location as it is.
func TestAcceptedCharactersReachLocation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for r := rune(0); r < 0x100; r++ {
		for _, destination := range []string{
			string(r) + "https://example.com/",
			"https://example.com/a" + string(r) + "b",
			"https://example.com/" + string(r),
		} {
			got := f.create(t, destination)
			if got.status != http.StatusCreated {
				continue
			}
			if _, location := f.location(t, *got.link.Key); location != destination {
				t.Errorf("%q: Location = %q", destination, location)
			}
		}
	}
}

// A body that would be read as another text than it is, or is not an object, is
// refused.
func TestMalformedBodies(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, body := range []string{
		"", "{", "null", "[]", `"x"`, "{}x", `{"destination":1}`, `{"destination":"https://example.com/","expiresAt":1}`,
		"{\"destination\":\"https://example.com/\xff\"}",
		`{"destination":"https://example.com/` + strings.Repeat("a", 70_000) + `"}`,
	} {
		if got := f.post(t, body); got.status != http.StatusBadRequest || got.code != "invalid_request" {
			t.Errorf("%.40q: %d %s, want 400 invalid_request", body, got.status, got.code)
		}
	}
	for _, contentType := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
		rec := f.request(t, http.MethodPost, "app.localhost", "/api/v1/links", contentType,
			`{"destination":"https://example.com/"}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("Content-Type %q: %d, want 400", contentType, rec.Code)
		}
	}
	// A lone surrogate is not a character, and would be stored as another one.
	if got := f.post(t, `{"destination":"https://example.com/\ud800"}`); got.fields["destination"] != "invalid_format" {
		t.Errorf("lone surrogate: %d %v", got.status, got.fields)
	}
	// The longest destination written with escapes still fits.
	long := strings.Repeat(`\ud83d\ude00`, 2048-len("https://example.com/"))
	if got := f.post(t, `{"destination":"https://example.com/`+long+`"}`); got.status != http.StatusCreated {
		t.Errorf("escaped longest destination: %d %v", got.status, got.fields)
	}
	if n := f.count(t); n != 1 {
		t.Errorf("links stored = %d, want 1", n)
	}
}

// AC-LNK-02: the new link has a key, no alias, its short address and its
// status. The other operations of the contract are not there.
func TestCreatedLink(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rec := f.request(t, http.MethodPost, "app.localhost", "/api/v1/links", "application/json; charset=utf-8",
		`{"destination":"https://example.com/page","alias":null}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var fields map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{"alias", "expiresAt"} {
		if _, ok := fields[absent]; ok {
			t.Errorf("the link has %s", absent)
		}
	}
	key, _ := fields["key"].(string)
	if len(key) != 7 || strings.Trim(key, base62) != "" {
		t.Errorf("key = %q", key)
	}
	if fields["shortUrl"] != shortURL+"/"+key || fields["status"] != "active" {
		t.Errorf("shortUrl = %v, status = %v", fields["shortUrl"], fields["status"])
	}

	var id, account string
	var createdAt time.Time
	err := f.db.Pool.QueryRow(t.Context(), "SELECT id::text, owner_id::text, created_at FROM links WHERE key = $1", key).
		Scan(&id, &account, &createdAt)
	if err != nil {
		t.Fatal(err)
	}
	if fields["id"] != id || account != owner || fields["createdAt"] != createdAt.UTC().Format(time.RFC3339Nano) {
		t.Errorf("link = %v; stored id %s, owner %s, created %s", fields, id, account, createdAt.UTC())
	}

	for _, test := range []struct{ method, host, path string }{
		{http.MethodGet, "app.localhost", "/api/v1/links"},
		{http.MethodGet, "app.localhost", "/api/v1/links/" + id},
		{http.MethodPost, "app.localhost", "/api/v1/links/" + id + "/deactivate"},
		{http.MethodPost, "s.localhost", "/api/v1/links"},
		{http.MethodPost, "other.localhost", "/api/v1/links"},
	} {
		rec := f.request(t, test.method, test.host, test.path, "application/json", `{"destination":"https://example.com/"}`)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s%s = %d, want no route", test.method, test.host, test.path, rec.Code)
		}
	}
	if n := f.count(t); n != 1 {
		t.Errorf("links stored = %d, want 1", n)
	}
}

// Every field is reported in one answer.
func TestAllFieldsAreReportedTogether(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	got := f.post(t, `{"alias":"a_c","expiresAt":"tomorrow"}`)
	want := map[string]string{"destination": "required", "alias": "invalid_format", "expiresAt": "invalid_format"}
	if got.status != http.StatusUnprocessableEntity || len(got.fields) != len(want) {
		t.Fatalf("%d %v, want %v", got.status, got.fields, want)
	}
	for field, code := range want {
		if got.fields[field] != code {
			t.Errorf("%s = %s, want %s", field, got.fields[field], code)
		}
	}
}

// AC-LNK-08: the expiration is optional and in the future, and what is returned
// is what is stored.
func TestExpiration(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	post := func(expiresAt string) answer {
		return f.post(t, `{"destination":"https://example.com/","expiresAt":`+expiresAt+`}`)
	}

	for expiresAt, code := range map[string]string{
		`""`:                          "invalid_format",
		`"2027-01-01"`:                "invalid_format",
		`"2027-01-01T00:00:00"`:       "invalid_format",
		`"2027-13-01T00:00:00Z"`:      "invalid_format",
		`"9999-12-31T23:59:59-10:00"`: "invalid_format",
		`"2026-12-24T12:00:00Z"`:      "not_in_future",
		`"2026-12-24T11:59:59Z"`:      "not_in_future",
		`"2026-12-24T14:00:00+02:00"`: "not_in_future",
		// Less than the microsecond that is stored.
		`"2026-12-24T12:00:00.0000009Z"`: "not_in_future",
		`"0000-01-01T00:00:00Z"`:         "not_in_future",
	} {
		got := post(expiresAt)
		if got.status != http.StatusUnprocessableEntity || got.fields["expiresAt"] != code {
			t.Errorf("%s: %d %v, want %s", expiresAt, got.status, got.fields, code)
		}
	}
	if n := f.count(t); n != 0 {
		t.Errorf("links stored = %d, want 0", n)
	}

	for expiresAt, want := range map[string]string{
		`"2026-12-24T12:00:00.000001Z"`:      "2026-12-24T12:00:00.000001Z",
		`"2026-12-24T09:00:01-03:00"`:        "2026-12-24T12:00:01Z",
		`"2027-01-01T00:00:00.123456789Z"`:   "2027-01-01T00:00:00.123456Z",
		`"2027-06-30T23:30:00.500000+05:30"`: "2027-06-30T18:00:00.5Z",
		`"9999-12-31T23:59:59.999999999Z"`:   "9999-12-31T23:59:59.999999Z",
		`null`:                               "",
	} {
		rec := f.request(t, http.MethodPost, "app.localhost", "/api/v1/links", "application/json",
			`{"destination":"https://example.com/","expiresAt":`+expiresAt+`}`)
		var body struct{ Key, ExpiresAt string }
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", expiresAt, rec.Code, rec.Body)
		}
		if body.ExpiresAt != want {
			t.Errorf("%s: returned %q, want %q", expiresAt, body.ExpiresAt, want)
		}
		var stored *time.Time
		err := f.db.Pool.QueryRow(t.Context(), "SELECT expires_at FROM links WHERE key = $1", body.Key).Scan(&stored)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if stored != nil {
			got = stored.UTC().Format(time.RFC3339Nano)
		}
		if got != want {
			t.Errorf("%s: stored %q, want %q", expiresAt, got, want)
		}
	}
}

// AC-LNK-01: without a session, 401; unverified, 403; both before the body is
// looked at.
func TestOnlyVerifiedAccountsCreate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, body := range []string{`{"destination":"https://example.com/"}`, "not json", `{"destination":"ftp://x"}`} {
		f.accounts.anonymous = true
		if got := f.post(t, body); got.status != http.StatusUnauthorized {
			t.Errorf("anonymous: %d, want 401", got.status)
		}
		f.accounts.anonymous, f.accounts.verified = false, false
		if got := f.post(t, body); got.status != http.StatusForbidden || got.code != "email_not_verified" {
			t.Errorf("unverified: %d %s, want 403", got.status, got.code)
		}
	}
	f.accounts.verified, f.accounts.err = true, errors.New("database is down")
	if got := f.post(t, `{"destination":"https://example.com/"}`); got.status != http.StatusInternalServerError ||
		got.code != "internal_error" {
		t.Errorf("verification unknown: %d %s, want 500", got.status, got.code)
	}
	if n := f.count(t); n != 0 {
		t.Errorf("links stored = %d, want 0", n)
	}
}

// keys gives the listed keys in turn, the last one forever, and counts the
// draws.
func keys(draws *int, list ...string) func() (string, error) {
	return func() (string, error) {
		key := list[min(*draws, len(list)-1)]
		*draws++
		return key, nil
	}
}

// AC-LNK-03: a collision is solved by drawing again, within a bound, and only a
// collision is.
func TestKeyCollisions(t *testing.T) {
	t.Parallel()
	const destination = "https://example.com/first-owner"
	f := newFixture(t)
	draws := 0
	f.module.SetKeys(keys(&draws, "taken00"))
	if got := f.create(t, destination); got.status != http.StatusCreated {
		t.Fatalf("first link: %d", got.status)
	}

	draws = 0
	f.module.SetKeys(keys(&draws, "taken00", "taken00", "fresh00"))
	got := f.create(t, "https://example.com/second")
	if got.status != http.StatusCreated || *got.link.Key != "fresh00" || draws != 3 {
		t.Fatalf("after a collision: %d %v, %d draws", got.status, got.link.Key, draws)
	}
	// The link that had the key is as it was.
	if _, location := f.location(t, "taken00"); location != destination {
		t.Errorf("Location = %q", location)
	}

	draws = 0
	f.module.SetKeys(keys(&draws, "taken00"))
	if got := f.create(t, destination); got.status != http.StatusInternalServerError || got.code != "internal_error" {
		t.Errorf("every key taken: %d %s", got.status, got.code)
	}
	if draws != links.MaxKeyAttempts {
		t.Errorf("draws = %d, want %d", draws, links.MaxKeyAttempts)
	}

	// Another error of the database is not retried: this key breaks the check
	// of its format.
	draws = 0
	f.module.SetKeys(keys(&draws, "bad"))
	if got := f.create(t, destination); got.status != http.StatusInternalServerError || draws != 1 {
		t.Errorf("another error: %d, %d draws, want 500 and 1", got.status, draws)
	}
	f.module.SetKeys(func() (string, error) { return "", errors.New("no randomness") })
	if got := f.create(t, destination); got.status != http.StatusInternalServerError {
		t.Errorf("no key: %d", got.status)
	}
	if n := f.count(t); n != 2 {
		t.Errorf("links stored = %d, want 2", n)
	}
	// A failure is logged without the key or the destination.
	log := f.log.String()
	if !strings.Contains(log, "link creation failed") {
		t.Errorf("the failures are not logged: %s", log)
	}
	// The reason is the code of the database, never its message, which may quote
	// a value: that of the refused format is here.
	if !strings.Contains(log, "database error, SQLSTATE 23514") {
		t.Errorf("the log has no code of the database: %s", log)
	}
	for _, secret := range []string{"taken00", "fresh00", "example.com", "violates", "links_key_format"} {
		if strings.Contains(log, secret) {
			t.Errorf("the log has %q: %s", secret, log)
		}
	}
}

// A database that is down is a 500, with nothing of the request in the log.
func TestCreateWithTheDatabaseDown(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.db.Pool.Close()
	if got := f.create(t, "https://example.com/secret-path"); got.status != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", got.status)
	}
	if log := f.log.String(); strings.Contains(log, "secret-path") {
		t.Errorf("the log has the destination: %s", log)
	}
}

// An own domain that cannot be compared stops the startup, and the message
// names its setting.
func TestOwnDomainThatCannotBeCompared(t *testing.T) {
	t.Parallel()
	for setting, settings := range map[string]links.Settings{
		"APP_URL":   {AppURL: "http://xn--a:8080", ShortURL: shortURL},
		"SHORT_URL": {AppURL: appURL, ShortURL: "http://xn--a:8080"},
	} {
		_, err := links.Register(http.NewServeMux(), nil, slog.New(slog.DiscardHandler), &accounts{}, refusing(0), settings)
		if err == nil || !strings.HasPrefix(err.Error(), setting+": ") {
			t.Errorf("%s: error = %v, want one naming it", setting, err)
		}
	}
}
