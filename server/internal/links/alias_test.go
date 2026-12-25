package links_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/postgres"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// ninetyDays is written out, apart from the constant of the module.
const ninetyDays = 2160 * time.Hour

// clock is a time that a test moves.
type clock struct{ at atomic.Pointer[time.Time] }

func (c *clock) set(t time.Time) { c.at.Store(&t) }
func (c *clock) read() time.Time { return *c.at.Load() }
func (f *fixture) clock() *clock {
	c := &clock{}
	c.set(now)
	f.module.SetClock(c.read)
	return c
}

// claim asks for alias, expiring at expiresAt unless it is zero.
func (f *fixture) claim(t *testing.T, alias, destination string, expiresAt time.Time) answer {
	t.Helper()
	body := map[string]string{"destination": destination, "alias": alias}
	if !expiresAt.IsZero() {
		body["expiresAt"] = expiresAt.Format(time.RFC3339Nano)
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return f.post(t, string(encoded))
}

func (f *fixture) claims(t *testing.T) (n int) {
	t.Helper()
	if err := f.db.Pool.QueryRow(t.Context(), "SELECT count(*) FROM alias_claims").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// unavailable reports whether the answer is the one of a taken alias, and
// nothing more.
func unavailable(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	const want = `{"code":"alias_unavailable","status":409,"title":"Conflict"}`
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body: %v", err)
	}
	encoded, err := json.Marshal(got)
	if err != nil || rec.Code != http.StatusConflict || string(encoded) != want ||
		rec.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("answer = %d %s, want %s", rec.Code, rec.Body, want)
	}
}

// AC-ALI-01, AC-ALI-02, AC-LNK-02: the alias takes the place of the key, in
// lowercase.
func TestCreatedAliasLink(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// A request with an alias draws no key.
	f.module.SetKeys(func() (string, error) {
		t.Error("a key was drawn")
		return "unused0", nil
	})
	rec := f.request(t, http.MethodPost, "app.localhost", "/api/v1/links", "application/json",
		`{"destination":"https://example.com/Page","alias":"My-Alias-9"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var fields map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{"key", "expiresAt"} {
		if _, ok := fields[absent]; ok {
			t.Errorf("the link has %s", absent)
		}
	}
	if fields["alias"] != "my-alias-9" || fields["shortUrl"] != shortURL+"/a/my-alias-9" || fields["status"] != "active" {
		t.Errorf("link = %v", fields)
	}
	var id, account, alias string
	var key *string
	var available *time.Time
	err := f.db.Pool.QueryRow(t.Context(), `SELECT l.id::text, l.owner_id::text, l.alias, l.key, c.available_at
		FROM alias_claims c JOIN links l ON l.id = c.link_id WHERE c.alias = 'my-alias-9'`).
		Scan(&id, &account, &alias, &key, &available)
	if err != nil {
		t.Fatal(err)
	}
	if id != fields["id"] || account != owner || alias != "my-alias-9" || key != nil || available != nil {
		t.Errorf("stored %s %s %s key=%v available=%v", id, account, alias, key, available)
	}
}

// AC-ALI-02: what is refused is neither trimmed nor corrected, and stores
// nothing.
func TestAliasFormats(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, test := range []struct{ alias, code string }{
		{"", "too_short"},
		{"ab", "too_short"},
		{"é", "too_short"},
		{strings.Repeat("a", 33), "too_long"},
		{" abc", "invalid_format"},
		{"abc ", "invalid_format"},
		{"   ", "invalid_format"},
		{"a_c", "invalid_format"},
		{"a/c", "invalid_format"},
		{"a.c", "invalid_format"},
		{"abc\n", "invalid_format"},
		{"ab\x00", "invalid_format"},
		{"café", "invalid_format"},
		{strings.Repeat("é", 32), "invalid_format"},
		// The Kelvin sign, whose lowercase is the ASCII k.
		{"ab\u212a", "invalid_format"},
		// The dotted capital I, whose lowercase is the ASCII i.
		{"ab\u0130", "invalid_format"},
	} {
		got := f.claim(t, test.alias, "https://example.com/", time.Time{})
		if got.status != http.StatusUnprocessableEntity || got.code != "validation_failed" ||
			len(got.fields) != 1 || got.fields["alias"] != test.code {
			t.Errorf("%q: %d %v, want 422 %s", test.alias, got.status, got.fields, test.code)
		}
	}
	// A value of the wrong type, as for the other fields.
	for _, value := range []string{"5", "false", "{}", `["abc"]`} {
		got := f.post(t, `{"destination":"https://example.com/","alias":`+value+`}`)
		if got.status != http.StatusBadRequest || got.code != "invalid_request" {
			t.Errorf("%s: %d %s, want 400", value, got.status, got.code)
		}
	}
	if links, claims := f.count(t), f.claims(t); links != 0 || claims != 0 {
		t.Fatalf("stored %d links and %d claims, want none", links, claims)
	}

	for _, alias := range []string{"abc", "123", "---", "-a-", strings.Repeat("Z", 32)} {
		got := f.claim(t, alias, "https://example.com/", time.Time{})
		if got.status != http.StatusCreated || *got.link.Alias != strings.ToLower(alias) || got.link.Key != nil {
			t.Errorf("%q: %d %v", alias, got.status, got.fields)
		}
	}
	// Null is a request without an alias.
	got := f.post(t, `{"destination":"https://example.com/","alias":null}`)
	if got.status != http.StatusCreated || got.link.Key == nil || got.link.Alias != nil {
		t.Errorf("null: %d %v", got.status, got.fields)
	}
}

// AC-ALI-03: a taken alias is refused to any account, its owner included, with
// an answer that says nothing about it, and nothing stored. Invalid fields come
// first.
func TestTakenAlias(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.module.SetKeys(func() (string, error) {
		t.Error("a key was drawn")
		return "unused0", nil
	})
	if got := f.claim(t, "taken", "https://example.com/first", time.Time{}); got.status != http.StatusCreated {
		t.Fatalf("first: %d", got.status)
	}
	post := func() *httptest.ResponseRecorder {
		return f.request(t, http.MethodPost, "app.localhost", "/api/v1/links", "application/json",
			`{"destination":"https://example.com/second","alias":"TaKeN"}`)
	}
	unavailable(t, post())
	// Another account holds it now: the same answer for the one that asks.
	if _, err := f.db.Pool.Exec(t.Context(), "UPDATE links SET owner_id = uuidv7()"); err != nil {
		t.Fatal(err)
	}
	unavailable(t, post())
	got := f.claim(t, "taken", "ftp://example.com/", time.Time{})
	if got.status != http.StatusUnprocessableEntity || got.fields["destination"] != "invalid_format" {
		t.Errorf("invalid destination: %d %v, want 422", got.status, got.fields)
	}
	if links, claims := f.count(t), f.claims(t); links != 1 || claims != 1 {
		t.Errorf("stored %d links and %d claims, want 1 and 1", links, claims)
	}
	if log := f.log.String(); log != "" {
		t.Errorf("a refusal was logged: %s", log)
	}
}

// AC-ALI-03, AC-ALI-04: the alias of an expired link is free 90 days after its
// expiration, from that instant on, and that of a link without one never.
func TestCooldown(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.clock()
	expiry := now.Add(time.Hour)
	free := expiry.Add(ninetyDays)

	for alias, expiresAt := range map[string]time.Time{"forever": {}, "expiring": expiry} {
		if got := f.claim(t, alias, "https://example.com/", expiresAt); got.status != http.StatusCreated {
			t.Fatalf("%s: %d", alias, got.status)
		}
	}
	for _, at := range []time.Time{
		now, expiry.Add(-time.Microsecond), expiry, free.Add(-24 * time.Hour), free.Add(-time.Microsecond),
		// Less than the microsecond that is stored must not count as it.
		free.Add(-time.Nanosecond),
	} {
		c.set(at)
		// The fixture has one account, which is the previous owner.
		if got := f.claim(t, "expiring", "https://example.com/", time.Time{}); got.status != http.StatusConflict {
			t.Errorf("at %s: %d, want 409", at, got.status)
		}
	}
	c.set(free.Add(10 * ninetyDays))
	if got := f.claim(t, "forever", "https://example.com/", time.Time{}); got.status != http.StatusConflict {
		t.Errorf("without expiration: %d, want 409", got.status)
	}
	if links, claims := f.count(t), f.claims(t); links != 2 || claims != 2 {
		t.Fatalf("stored %d links and %d claims, want 2 and 2", links, claims)
	}

	for i, at := range []time.Time{free, free.Add(time.Microsecond), free.Add(365 * 24 * time.Hour)} {
		alias := fmt.Sprintf("released-%d", i)
		c.set(now)
		if got := f.claim(t, alias, "https://example.com/old", expiry); got.status != http.StatusCreated {
			t.Fatalf("%s: %d", alias, got.status)
		}
		c.set(at)
		if got := f.claim(t, alias, "https://example.com/new", time.Time{}); got.status != http.StatusCreated {
			t.Errorf("at %s: %d, want 201", at, got.status)
		}
		// The new link has no expiration, so the alias is never free again.
		c.set(at.Add(100 * ninetyDays))
		if got := f.claim(t, alias, "https://example.com/third", time.Time{}); got.status != http.StatusConflict {
			t.Errorf("after the takeover: %d, want 409", got.status)
		}
	}
}

// AC-ALI-03, AC-ALI-04: a deactivated link holds its alias until the date of
// its claim. Deactivation does not exist yet: the state is written here.
func TestCooldownOfADeactivatedLink(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.clock()
	if got := f.claim(t, "gone", "https://example.com/", time.Time{}); got.status != http.StatusCreated {
		t.Fatalf("first: %d", got.status)
	}
	free := now.Add(ninetyDays)
	_, err := f.db.Pool.Exec(t.Context(), `WITH l AS (UPDATE links SET deactivated_at = $1 RETURNING id)
		UPDATE alias_claims SET available_at = $2 WHERE link_id IN (SELECT id FROM l)`, now, free)
	if err != nil {
		t.Fatal(err)
	}
	c.set(free.Add(-time.Microsecond))
	if got := f.claim(t, "gone", "https://example.com/", time.Time{}); got.status != http.StatusConflict {
		t.Errorf("before: %d, want 409", got.status)
	}
	c.set(free)
	if got := f.claim(t, "gone", "https://example.com/", time.Time{}); got.status != http.StatusCreated {
		t.Errorf("at the date: %d, want 201", got.status)
	}
}

// AC-ALI-04: 90 days are 2160 hours, also across a change of daylight saving in
// the time zone of the database session.
func TestCooldownIgnoresDaylightSaving(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.db.Pool.Exec(t.Context(), `DO $$ BEGIN
		EXECUTE format('ALTER DATABASE %I SET timezone = ''America/New_York''', current_database()); END $$`); err != nil {
		t.Fatal(err)
	}
	// Only new connections take the setting.
	f.db.Pool.Reset()
	var zone string
	if err := f.db.Pool.QueryRow(t.Context(), "SHOW timezone").Scan(&zone); err != nil || zone != "America/New_York" {
		t.Fatalf("timezone = %q, %v", zone, err)
	}
	c := f.clock()
	// Clocks there go forward on 2027-03-14 and back on 2027-11-07.
	for i, expiry := range []time.Time{
		time.Date(2027, 3, 14, 6, 30, 0, 0, time.UTC),
		time.Date(2027, 2, 1, 12, 0, 0, 0, time.UTC),
		time.Date(2027, 11, 7, 5, 30, 0, 0, time.UTC),
		time.Date(2027, 9, 1, 12, 0, 0, 0, time.UTC),
		time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC),
	} {
		alias := fmt.Sprintf("zone-%d", i)
		c.set(now)
		if got := f.claim(t, alias, "https://example.com/", expiry); got.status != http.StatusCreated {
			t.Fatalf("%s: %d", expiry, got.status)
		}
		var stored time.Time
		if err := f.db.Pool.QueryRow(t.Context(), "SELECT available_at FROM alias_claims WHERE alias = $1", alias).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if got := stored.Sub(expiry); got != ninetyDays {
			t.Errorf("%s: available %s after the expiration, want %s", expiry, got, ninetyDays)
		}
		c.set(expiry.Add(ninetyDays - time.Microsecond))
		if got := f.claim(t, alias, "https://example.com/", time.Time{}); got.status != http.StatusConflict {
			t.Errorf("%s: before the date: %d, want 409", expiry, got.status)
		}
		c.set(expiry.Add(ninetyDays))
		if got := f.claim(t, alias, "https://example.com/", time.Time{}); got.status != http.StatusCreated {
			t.Errorf("%s: at the date: %d, want 201", expiry, got.status)
		}
	}
}

// AC-RED-02, AC-ALI-01: the alias redirects in any case, answers 410 while its
// link is expired, and leads to the new link once taken over. The old link
// keeps its row, and the new one has an ID of its own.
func TestAliasRedirect(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var at atomic.Pointer[time.Time]
	at.Store(&now)
	read := func() time.Time { return *at.Load() }
	f.module.SetClock(read)
	f.serveRedirects(t, read)

	const first, second = "https://example.com/First?Q=1", "https://example.com/Second"
	check := func(status int, destination string) {
		t.Helper()
		for _, alias := range []string{"my-link", "MY-LINK", "My-Link"} {
			if got, location := f.location(t, "a/"+alias); got != status || location != destination {
				t.Errorf("%s: %d %q, want %d %q", alias, got, location, status, destination)
			}
		}
	}
	check(http.StatusNotFound, "")
	expiry := now.Add(time.Hour)
	old := f.claim(t, "My-Link", first, expiry)
	if old.status != http.StatusCreated {
		t.Fatalf("first: %d", old.status)
	}
	check(http.StatusFound, first)
	free := expiry.Add(ninetyDays)
	for _, moment := range []time.Time{expiry, free.Add(-time.Microsecond), free} {
		at.Store(&moment)
		check(http.StatusGone, "")
	}
	renewed := f.claim(t, "my-link", second, time.Time{})
	if renewed.status != http.StatusCreated || renewed.link.Id == old.link.Id {
		t.Fatalf("takeover: %d, ID %s", renewed.status, renewed.link.Id)
	}
	check(http.StatusFound, second)

	var id pgtype.UUID
	var destination string
	var expires time.Time
	err := f.db.Pool.QueryRow(t.Context(),
		"SELECT id, destination, expires_at FROM links WHERE id = $1 AND alias = 'my-link'", old.link.Id).
		Scan(&id, &destination, &expires)
	if err != nil || destination != first || !expires.Equal(expiry) {
		t.Errorf("old link = %q %s, %v", destination, expires, err)
	}
	if links, claims := f.count(t), f.claims(t); links != 2 || claims != 1 {
		t.Errorf("stored %d links and %d claims, want 2 and 1", links, claims)
	}
}

// AC-ALI-05: of 50 requests at once for one alias, from different accounts and
// in mixed case, exactly one succeeds, whether the alias is new or released.
// The pool has the size and the time limit of the management pool, so 10 run at
// a time and the others wait for a connection.
func TestConcurrentClaims(t *testing.T) {
	t.Parallel()
	const requests, rounds = 50, 20
	db := testkit.Postgres(t)
	pool, err := postgres.NewPool(t.Context(), config.NewSecret(db.DSN), config.Pool{MaxConns: 10, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	mux := newModuleMux(t, pool)

	for _, released := range []bool{false, true} {
		for round := range rounds {
			alias := fmt.Sprintf("race-%t-%d", released, round)
			before := 0
			if released {
				before = 1
				_, err := db.Pool.Exec(t.Context(), `WITH l AS (
						INSERT INTO links (owner_id, alias, destination, expires_at)
						VALUES (uuidv7(), $1, 'https://example.com/', $2) RETURNING id, alias)
					INSERT INTO alias_claims (alias, link_id, available_at) SELECT alias, id, $3 FROM l`,
					alias, now.Add(-ninetyDays-time.Hour), now.Add(-time.Hour))
				if err != nil {
					t.Fatal(err)
				}
			}
			var wg sync.WaitGroup
			start := make(chan struct{})
			statuses := make([]int, requests)
			for i := range requests {
				asked := alias
				if i%2 == 0 {
					asked = strings.ToUpper(alias)
				} else if i%3 == 0 {
					asked = "R" + alias[1:]
				}
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/links",
					strings.NewReader(`{"destination":"https://example.com/","alias":"`+asked+`"}`))
				req.Host = "app.localhost"
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set(accountHeader, fmt.Sprintf("0190b3c4-0000-7000-8000-%012d", i+1))
				wg.Go(func() {
					rec := httptest.NewRecorder()
					<-start
					mux.ServeHTTP(rec, req)
					statuses[i] = rec.Code
				})
			}
			close(start)
			wg.Wait()

			count := map[int]int{}
			for _, status := range statuses {
				count[status]++
			}
			if count[http.StatusCreated] != 1 || count[http.StatusConflict] != requests-1 {
				t.Fatalf("%s: answers = %v, want one 201 and %d 409", alias, count, requests-1)
			}
			var stored, claimed int
			err := db.Pool.QueryRow(t.Context(), `SELECT
				(SELECT count(*) FROM links WHERE alias = $1),
				(SELECT count(*) FROM alias_claims c JOIN links l ON l.id = c.link_id
				 WHERE c.alias = $1 AND l.expires_at IS NULL)`, alias).Scan(&stored, &claimed)
			if err != nil || stored != before+1 || claimed != 1 {
				t.Fatalf("%s: %d links and %d claims of the new one, %v; want %d and 1", alias, stored, claimed, err, before+1)
			}
		}
	}
}

// AC-ALI-01, AC-LNK-02: a database that fails is a 500, with nothing of the
// request in the log, and no key instead of the alias.
func TestAliasCreationFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.module.SetKeys(func() (string, error) {
		t.Error("a key was drawn")
		return "unused0", nil
	})
	// The link is refused after the claim, which must not stay either.
	if _, err := f.db.Pool.Exec(t.Context(),
		"ALTER TABLE links ADD CONSTRAINT refuse_all CHECK (destination = '') NOT VALID"); err != nil {
		t.Fatal(err)
	}
	got := f.claim(t, "secret-alias", "https://example.com/secret-path", time.Time{})
	if got.status != http.StatusInternalServerError || got.code != "internal_error" {
		t.Errorf("status = %d %s, want 500", got.status, got.code)
	}
	if links, claims := f.count(t), f.claims(t); links != 0 || claims != 0 {
		t.Errorf("stored %d links and %d claims, want none", links, claims)
	}
	log := f.log.String()
	if !strings.Contains(log, "database error, SQLSTATE 23514") {
		t.Errorf("log = %s", log)
	}
	for _, secret := range []string{"secret", "example.com", "violates", "refuse_all"} {
		if strings.Contains(log, secret) {
			t.Errorf("the log has %q: %s", secret, log)
		}
	}
}

// newModuleMux serves a module over pool, for accounts named by accountHeader.
func newModuleMux(t *testing.T, pool *pgxpool.Pool) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	m, err := links.Register(mux, pool, discardLogger(), &accounts{verified: true},
		newLimiter(t, testkit.RedisState(t).Addr, "10000", "1h"), links.Settings{AppURL: appURL, ShortURL: shortURL})
	if err != nil {
		t.Fatal(err)
	}
	m.SetClock(func() time.Time { return now })
	return mux
}
