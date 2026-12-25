package links_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/identity"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/internal/db"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
)

const (
	other = "0190b3c4-0000-7000-8000-000000000002"
	// absent is a UUID that no link has.
	absent = "0190b3c4-0000-7000-8000-0000000000ff"
)

// send makes a request of an account on the host of the application.
func (f *fixture) send(t *testing.T, account, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, "/api/v1"+path, nil)
	req.Host = "app.localhost:8140"
	req.Header.Set(accountHeader, account)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	return rec
}

func (f *fixture) page(t *testing.T, account, query string) links.LinkPage {
	t.Helper()
	rec := f.send(t, account, http.MethodGet, "/links"+query)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("list %q = %d %s", query, rec.Code, rec.Body)
	}
	var page links.LinkPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func (f *fixture) read(t *testing.T, id string) links.Link {
	t.Helper()
	rec := f.send(t, owner, http.MethodGet, "/links/"+id)
	if rec.Code != http.StatusOK {
		t.Fatalf("read = %d %s", rec.Code, rec.Body)
	}
	var link links.Link
	if err := json.Unmarshal(rec.Body.Bytes(), &link); err != nil {
		t.Fatal(err)
	}
	return link
}

func (f *fixture) deactivate(t *testing.T, id string) {
	t.Helper()
	rec := f.send(t, owner, http.MethodPost, "/links/"+id+"/deactivate")
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("deactivate = %d %s, want 204", rec.Code, rec.Body)
	}
}

// dates are the deactivation of a link and the date of the claim it holds, as
// stored, "" for none.
func (f *fixture) dates(t *testing.T, id string) (deactivated, available string) {
	t.Helper()
	var d, a *time.Time
	err := f.db.Pool.QueryRow(t.Context(), `SELECT l.deactivated_at, c.available_at
		FROM links l LEFT JOIN alias_claims c ON c.link_id = l.id WHERE l.id = $1`, id).Scan(&d, &a)
	if err != nil {
		t.Fatal(err)
	}
	return instant(d), instant(a)
}

func instant(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// AC-LNK-12, AC-LNK-09, AC-AUT-12: someone else's link is answered as one that
// does not exist, and stays as it was.
func TestOwnership(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	theirs := f.claim(t, "their-alias", "https://example.com/theirs", time.Time{}).link.Id

	ids := []string{theirs, absent, "x", "123", strings.ReplaceAll(theirs, "-", ""),
		strings.ReplaceAll(theirs, "-", "_"), theirs + "0", "zzzzzzzz-0000-7000-8000-000000000000", "%27%20OR%201=1"}
	for _, route := range []struct{ method, suffix string }{
		{http.MethodGet, ""},
		{http.MethodPost, "/deactivate"},
	} {
		var first *httptest.ResponseRecorder
		for _, id := range ids {
			rec := f.send(t, other, route.method, "/links/"+id+route.suffix)
			if first == nil {
				first = rec
				if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"not_found"`) ||
					rec.Header().Get("Content-Type") != "application/problem+json" {
					t.Fatalf("%s %s: %d %s", route.method, route.suffix, rec.Code, rec.Body)
				}
				continue
			}
			if rec.Code != first.Code || rec.Body.String() != first.Body.String() ||
				!maps.EqualFunc(rec.Header(), first.Header(), slices.Equal) {
				t.Errorf("%s %q%s = %d %v %s, unlike the link of another account", route.method, id, route.suffix,
					rec.Code, rec.Header(), rec.Body)
			}
		}
	}
	if page := f.page(t, other, ""); len(page.Items) != 0 {
		t.Errorf("another account lists %v", page.Items)
	}
	if deactivated, available := f.dates(t, theirs); deactivated != "" || available != "" {
		t.Errorf("after another account: deactivated %q, available %q", deactivated, available)
	}
	// An upper case UUID is the same link for its owner.
	if got := f.read(t, strings.ToUpper(theirs)); got.Id != theirs {
		t.Errorf("read = %v", got)
	}

	f.accounts.anonymous = true
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/links"},
		{http.MethodGet, "/links/" + theirs},
		{http.MethodPost, "/links/" + theirs + "/deactivate"},
		{http.MethodGet, "/links/x"},
	} {
		if rec := f.send(t, owner, route.method, route.path); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a session = %d", route.method, route.path, rec.Code)
		}
	}
	// Only creation needs a verified email.
	f.accounts.anonymous, f.accounts.verified = false, false
	f.page(t, owner, "")
	f.read(t, theirs)

	// Behind the protection that the server puts before every route.
	protected := identity.RefuseOtherOrigins(f.mux)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/links/"+theirs+"/deactivate", nil)
	req.Host = "app.localhost:8140"
	req.Header.Set("Origin", "http://s.localhost:8140")
	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, req)
	if deactivated, _ := f.dates(t, theirs); rec.Code != http.StatusForbidden || deactivated != "" {
		t.Errorf("from another origin = %d, deactivated %q", rec.Code, deactivated)
	}
	f.deactivate(t, theirs)
}

// AC-LNK-11, AC-LNK-10: what creation returned is what the details and the list
// return, with the properties of the contract and no other.
func TestLinkReads(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if got := f.send(t, owner, http.MethodGet, "/links").Body.String(); got != `{"items":[]}`+"\n" {
		t.Errorf("empty list = %s", got)
	}
	var created []map[string]any
	for _, body := range []string{
		`{"destination":"https://example.com/Page?q=1"}`,
		`{"destination":"https://example.com/é","alias":"My-Page","expiresAt":"2027-01-02T03:04:05.123456789+02:00"}`,
	} {
		rec := f.request(t, http.MethodPost, "app.localhost", "/api/v1/links", "application/json", body)
		var link map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &link); err != nil || rec.Code != http.StatusCreated {
			t.Fatalf("create = %d %s", rec.Code, rec.Body)
		}
		created = append(created, link)
	}
	var listed struct{ Items []map[string]any }
	rec := f.send(t, owner, http.MethodGet, "/links")
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed.Items) != 2 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "nextCursor") {
		t.Errorf("the last page has nextCursor: %s", rec.Body)
	}
	for i, want := range created {
		var got map[string]any
		id, ok := want["id"].(string)
		if !ok {
			t.Fatalf("created = %v", want)
		}
		rec := f.send(t, owner, http.MethodGet, "/links/"+id)
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK ||
			rec.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("read = %d %s", rec.Code, rec.Body)
		}
		// Newest first.
		if !maps.Equal(got, want) || !maps.Equal(listed.Items[len(created)-1-i], want) {
			t.Errorf("created %v\nread %v\nlisted %v", want, got, listed.Items[len(created)-1-i])
		}
		if at, _ := got["createdAt"].(string); !strings.HasSuffix(at, "Z") {
			t.Errorf("createdAt = %q, want UTC", at)
		}
	}
	if created[1]["expiresAt"] != "2027-01-02T01:04:05.123456Z" || created[1]["shortUrl"] != shortURL+"/a/my-page" {
		t.Errorf("alias link = %v", created[1])
	}
}

// insert stores n links of an account, with keys that start with prefix, and
// returns their IDs, newest first.
func (f *fixture) insert(t *testing.T, account, prefix string, n int) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range n {
		key := fmt.Sprintf("%s%0*d", prefix, 7-len(prefix), i)
		linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: account, Key: key})
		if err := f.db.Pool.QueryRow(t.Context(), "SELECT id::text FROM links WHERE key = $1", key).Scan(&ids[n-1-i]); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

// walk reads every page of an account, and calls between after each one.
func (f *fixture) walk(t *testing.T, account string, limit int, between func()) (ids []string, sizes []int) {
	t.Helper()
	query := fmt.Sprintf("?limit=%d", limit)
	for {
		page := f.page(t, account, query)
		sizes = append(sizes, len(page.Items))
		for _, link := range page.Items {
			ids = append(ids, link.Id)
		}
		if page.NextCursor == nil {
			return ids, sizes
		}
		if len(sizes) > 100 {
			t.Fatal("the pages do not end")
		}
		query = fmt.Sprintf("?limit=%d&cursor=%s", limit, *page.NextCursor)
		between()
	}
}

// AC-LNK-11, AC-LNK-12: every link of the account once, newest first, with no
// empty last page and nothing of another account.
func TestPages(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		links, limit int
		sizes        []int
	}{
		{0, 5, []int{0}},
		{1, 5, []int{1}},
		{5, 5, []int{5}},
		{6, 5, []int{5, 1}},
		{17, 5, []int{5, 5, 5, 2}},
		{3, 1, []int{1, 1, 1}},
	} {
		t.Run(fmt.Sprintf("%d by %d", test.links, test.limit), func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			var want []string
			// Another account's links between them.
			for i := range test.links {
				f.insert(t, other, fmt.Sprintf("o%02d", i), 1)
				want = append(f.insert(t, owner, fmt.Sprintf("m%02d", i), 1), want...)
			}
			created := 0
			got, sizes := f.walk(t, owner, test.limit, func() {
				created++
				f.insert(t, owner, fmt.Sprintf("n%02d", created), 1)
				f.create(t, "https://example.com/meanwhile")
			})
			if !slices.Equal(got, want) || !slices.Equal(sizes, test.sizes) {
				t.Errorf("pages %v of %v\nwant %v of %v", sizes, got, test.sizes, want)
			}
		})
	}
}

// AC-LNK-11, AC-LNK-12: the limit and the cursor of the list.
func TestPageParameters(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	theirs := f.insert(t, other, "o", 30)
	mine := f.insert(t, owner, "m", 101)

	for query, want := range map[string]int{"": 20, "?limit=1": 1, "?limit=100": 100, "?limit=20": 20, "?other=x": 20} {
		if page := f.page(t, owner, query); len(page.Items) != want || page.NextCursor == nil {
			t.Errorf("%q: %d items, want %d and a cursor", query, len(page.Items), want)
		}
	}
	cursor := *f.page(t, owner, "?limit=1").NextCursor
	invalid := []string{
		"limit=0", "limit=101", "limit=-1", "limit=abc", "limit=", "limit", "limit=1.5", "limit=%2B5",
		"limit=4294967297", "limit=5&limit=5", "limit=5&limit=", "limit=%zz",
		"cursor=", "cursor=abc", "cursor=" + cursor[:len(cursor)-1], "cursor=" + cursor + "A",
		"cursor=" + cursor + "%3D%3D", "cursor=!" + cursor[1:], "cursor=" + cursor[:21] + "%0A",
		"cursor=" + cursor + "%0A",
		// Bits past the last byte, which only a strict decoder refuses.
		"cursor=" + base64.RawURLEncoding.EncodeToString(make([]byte, 16))[:21] + "B",
		"cursor=" + cursor + "&cursor=" + cursor,
	}
	for _, query := range invalid {
		rec := f.send(t, owner, http.MethodGet, "/links?"+query)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
			t.Errorf("%q = %d %s, want 400", query, rec.Code, rec.Body)
		}
	}

	// The cursor of another account, whose links are older than the caller's:
	// nothing of the caller comes before it, and nothing of theirs shows.
	foreign := *f.page(t, other, "?limit=1").NextCursor
	if page := f.page(t, owner, "?cursor="+foreign); len(page.Items) != 0 || page.NextCursor != nil {
		t.Errorf("with the cursor of an older account: %v", page.Items)
	}
	// And the other way around, only links of the caller follow.
	page := f.page(t, other, "?limit=100&cursor="+cursor)
	if len(page.Items) != len(theirs) || page.Items[0].Id != theirs[0] {
		t.Errorf("with a newer cursor of another account: %d items", len(page.Items))
	}
	// A cursor of a link that is not there is a position like any other.
	gone := *f.page(t, owner, "?limit=2").NextCursor
	if _, err := f.db.Pool.Exec(t.Context(), "DELETE FROM links WHERE id = $1", mine[1]); err != nil {
		t.Fatal(err)
	}
	if page := f.page(t, owner, "?limit=1&cursor="+gone); len(page.Items) != 1 || page.Items[0].Id != mine[2] {
		t.Errorf("after a link that is not there: %v", page.Items)
	}
}

// AC-RED-06, AC-LNK-11: the list, the details and the redirect agree on what a
// link is, whichever happened first, to the microsecond.
func TestStatusAgreesWithRedirect(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const µs = time.Microsecond
	at := func(d time.Duration) *time.Time {
		moment := now.Add(d)
		return &moment
	}
	const active, expired, deactivated = links.LinkStatusActive, links.LinkStatusExpired, links.LinkStatusDeactivated
	tests := []struct {
		expires, deactivated *time.Time
		want                 links.LinkStatus
	}{
		{nil, nil, active},
		{at(time.Hour), nil, active},
		{at(µs), nil, active},
		{at(0), nil, expired},
		{at(-µs), nil, expired},
		{at(-time.Hour), nil, expired},
		{nil, at(-time.Hour), deactivated},
		{nil, at(0), deactivated},
		// Deactivated by an instance whose clock is ahead.
		{nil, at(time.Hour), deactivated},
		{at(time.Hour), at(-time.Hour), deactivated},
		{at(-time.Hour), at(-2 * time.Hour), deactivated},
		{at(-2 * time.Hour), at(-time.Hour), expired},
		{at(-time.Hour), at(-time.Hour), expired},
		{at(-time.Hour), at(-time.Hour + µs), expired},
		{at(-time.Hour), at(-time.Hour - µs), deactivated},
		{at(0), at(0), expired},
		{at(0), at(-µs), deactivated},
		{at(µs), at(0), deactivated},
		{at(-µs), at(0), expired},
	}
	ids := map[string]int{}
	for i, test := range tests {
		key := fmt.Sprintf("case%03d", i)
		linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: owner, Key: key, ExpiresAt: test.expires, DeactivatedAt: test.deactivated})
		var id string
		if err := f.db.Pool.QueryRow(t.Context(), "SELECT id::text FROM links WHERE key = $1", key).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[id] = i
	}
	pages := map[links.LinkStatus]string{expired: "Link expired", deactivated: "Link deactivated"}
	visit := func(i int) links.LinkStatus {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, f.short.URL+"/"+fmt.Sprintf("case%03d", i), nil)
		rec := httptest.NewRecorder()
		f.short.Config.Handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusFound {
			return active
		}
		body, _ := io.ReadAll(rec.Body)
		for status, title := range pages {
			if rec.Code == http.StatusGone && strings.Contains(string(body), "<title>"+title+"</title>") {
				return status
			}
		}
		t.Fatalf("case %d: visit = %d", i, rec.Code)
		return ""
	}
	clock := f.clock()
	f.serveRedirects(t, clock.read)
	check := func(moment time.Duration) {
		clock.set(now.Add(moment))
		for _, listed := range f.page(t, owner, "?limit=100").Items {
			i := ids[listed.Id]
			detail, redirected := f.read(t, listed.Id).Status, visit(i)
			if listed.Status != redirected || detail != redirected {
				t.Errorf("case %d at %v: list %s, details %s, redirect %s", i, moment, listed.Status, detail, redirected)
			}
			if moment == 0 && redirected != tests[i].want {
				t.Errorf("case %d: %s, want %s", i, redirected, tests[i].want)
			}
		}
	}
	for _, moment := range []time.Duration{0, -µs, µs, -time.Nanosecond, time.Nanosecond, -time.Hour, time.Hour} {
		check(moment)
	}
}

// AC-ALI-04, AC-LNK-09: the cooldown counts from whichever ended the link
// first, a repeat moves nothing, and a link with a key has no claim.
func TestDeactivationAndCooldown(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	clock := f.clock()
	day := 24 * time.Hour

	for name, test := range map[string]struct {
		expiresIn, deactivatedAfter time.Duration
		available                   time.Duration
		want                        links.LinkStatus
	}{
		"no expiration":    {0, time.Hour, time.Hour + ninetyDays, links.LinkStatusDeactivated},
		"before it":        {10 * day, time.Hour, time.Hour + ninetyDays, links.LinkStatusDeactivated},
		"at it":            {day, day, day + ninetyDays, links.LinkStatusExpired},
		"after it":         {day, 30 * day, day + ninetyDays, links.LinkStatusExpired},
		"past the cooling": {day, 200 * day, day + ninetyDays, links.LinkStatusExpired},
	} {
		clock.set(now)
		var expiresAt time.Time
		if test.expiresIn != 0 {
			expiresAt = now.Add(test.expiresIn)
		}
		alias := strings.ReplaceAll(name, " ", "-")
		id := f.claim(t, alias, "https://example.com/", expiresAt).link.Id

		ended := now.Add(test.deactivatedAfter)
		clock.set(ended)
		f.deactivate(t, id)
		want := [2]string{instant(&ended), instant(new(now.Add(test.available)))}
		if d, a := f.dates(t, id); [2]string{d, a} != want {
			t.Errorf("%s: deactivated %s, available %s, want %v", name, d, a, want)
		}
		clock.set(ended.Add(400 * day))
		f.deactivate(t, id)
		if d, a := f.dates(t, id); [2]string{d, a} != want {
			t.Errorf("%s, repeated: deactivated %s, available %s, want %v", name, d, a, want)
		}
		if got := f.read(t, id).Status; got != test.want {
			t.Errorf("%s: status %s, want %s", name, got, test.want)
		}
	}

	// The claim is free from the 90th day on, and not an instant before.
	clock.set(now.Add(time.Hour + ninetyDays - time.Microsecond))
	unavailable(t, f.request(t, http.MethodPost, "app.localhost", "/api/v1/links", "application/json",
		`{"destination":"https://example.com/","alias":"no-expiration"}`))
	clock.set(now.Add(time.Hour + ninetyDays))
	if got := f.claim(t, "no-expiration", "https://example.com/new", time.Time{}); got.status != http.StatusCreated {
		t.Errorf("after the cooldown = %d", got.status)
	}

	// Less than a microsecond before its expiration, the link is deactivated: the
	// stored instant is never rounded up to the expiration.
	clock.set(now)
	expiry := now.Add(time.Hour)
	almost := f.claim(t, "almost-expired", "https://example.com/", expiry).link.Id
	clock.set(expiry.Add(-400 * time.Nanosecond))
	f.deactivate(t, almost)
	if d, _ := f.dates(t, almost); d != instant(new(expiry.Add(-time.Microsecond))) {
		t.Errorf("deactivated %s just before %s", d, instant(&expiry))
	}
	clock.set(expiry)
	if got := f.read(t, almost).Status; got != links.LinkStatusDeactivated {
		t.Errorf("status = %s, want deactivated", got)
	}

	// A link with a key has no claim, which is not an error.
	clock.set(now)
	claims := f.claims(t)
	id := f.create(t, "https://example.com/").link.Id
	f.deactivate(t, id)
	f.deactivate(t, id)
	if d, a := f.dates(t, id); d != instant(&now) || a != "" || f.claims(t) != claims {
		t.Errorf("key link: deactivated %s, available %s", d, a)
	}
}

// AC-ALI-04: a link whose alias another one took does not touch that claim.
func TestDeactivationAfterTakeover(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	clock := f.clock()
	old := f.claim(t, "taken-over", "https://example.com/old", now.Add(time.Hour)).link.Id
	clock.set(now.Add(time.Hour + ninetyDays))
	holder := f.claim(t, "taken-over", "https://example.com/new", time.Time{}).link.Id

	f.deactivate(t, old)
	if d, _ := f.dates(t, old); d == "" {
		t.Error("the old link is not deactivated")
	}
	if d, a := f.dates(t, holder); d != "" || a != "" {
		t.Errorf("new holder: deactivated %q, available %q, want neither", d, a)
	}
}

// AC-ALI-04, AC-LNK-09: the link and its claim change together or not at all.
func TestDeactivationIsAtomic(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.claim(t, "secret-alias", "https://example.com/secret-path", time.Time{}).link.Id
	if _, err := f.db.Pool.Exec(t.Context(),
		"ALTER TABLE alias_claims ADD CONSTRAINT refuse_all CHECK (available_at IS NULL) NOT VALID"); err != nil {
		t.Fatal(err)
	}
	rec := f.send(t, owner, http.MethodPost, "/links/"+id+"/deactivate")
	if d, a := f.dates(t, id); rec.Code != http.StatusInternalServerError || d != "" || a != "" {
		t.Errorf("= %d, deactivated %q, available %q", rec.Code, d, a)
	}
	log := f.log.String()
	if !strings.Contains(log, "database error, SQLSTATE 23514") {
		t.Errorf("log = %s", log)
	}
	for _, secret := range []string{"secret", "example.com", "violates", "refuse_all", id} {
		if strings.Contains(log, secret) {
			t.Errorf("the log has %q: %s", secret, log)
		}
	}
}

// Failures of the database are a 500, and a client that left is recorded as one,
// with nothing of the request in the log.
func TestManagementFailures(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.create(t, "https://example.com/secret-path").link.Id
	cursor := base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	routes := []struct{ method, path string }{
		{http.MethodGet, "/links?cursor=" + cursor},
		{http.MethodGet, "/links/" + id},
		{http.MethodPost, "/links/" + id + "/deactivate"},
	}

	gone, cancel := context.WithCancel(t.Context())
	cancel()
	for _, route := range routes {
		req := httptest.NewRequestWithContext(gone, route.method, "/api/v1"+route.path, nil)
		req.Host = "app.localhost"
		rec := httptest.NewRecorder()
		f.mux.ServeHTTP(rec, req)
		if rec.Code != 499 {
			t.Errorf("%s %s of a client that left = %d, want 499", route.method, route.path, rec.Code)
		}
	}
	if log := f.log.String(); log != "" {
		t.Errorf("log = %s", log)
	}

	if _, err := f.db.Pool.Exec(t.Context(), "ALTER TABLE links RENAME COLUMN destination TO renamed"); err != nil {
		t.Fatal(err)
	}
	// The statement of a deactivation reads no destination.
	if _, err := f.db.Pool.Exec(t.Context(), "ALTER TABLE links RENAME COLUMN deactivated_at TO renamed_too"); err != nil {
		t.Fatal(err)
	}
	for _, route := range routes {
		rec := f.send(t, owner, route.method, route.path)
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"internal_error"`) {
			t.Errorf("%s %s = %d %s, want 500", route.method, route.path, rec.Code, rec.Body)
		}
	}
	log := f.log.String()
	for _, secret := range []string{"secret", "example.com", id, cursor} {
		if strings.Contains(log, secret) {
			t.Errorf("the log has %q: %s", secret, log)
		}
	}
}

// AC-LNK-09: 50 deactivations of one link at once are 50 successes and leave one
// date.
func TestConcurrentDeactivations(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	clock := f.clock()
	id := f.claim(t, "crowded", "https://example.com/", time.Time{}).link.Id

	// Each request reads another time.
	var mu sync.Mutex
	reads := 0
	f.module.SetClock(func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		reads++
		return clock.read().Add(time.Duration(reads) * time.Second)
	})
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 50 {
		wg.Go(func() {
			<-start
			if rec := f.send(t, owner, http.MethodPost, "/links/"+id+"/deactivate"); rec.Code != http.StatusNoContent {
				t.Errorf("deactivate = %d %s", rec.Code, rec.Body)
			}
		})
	}
	close(start)
	wg.Wait()
	d, a := f.dates(t, id)
	deactivatedAt, err := time.Parse(time.RFC3339Nano, d)
	if err != nil || a != instant(new(deactivatedAt.Add(ninetyDays))) {
		t.Fatalf("deactivated %q, available %q", d, a)
	}
}

// AC-LNK-09: a repeat that arrives while the first deactivation is still open
// waits for it, and moves neither date.
func TestRepeatWhileDeactivationIsOpen(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	clock := f.clock()
	id := f.claim(t, "repeated", "https://example.com/", time.Time{}).link.Id

	tx := f.begin(t)
	found, err := db.New(tx).DeactivateLink(t.Context(), db.DeactivateLinkParams{
		ID: uuidOf(t, id), OwnerID: uuidOf(t, owner), Now: now, AvailableAt: now.Add(ninetyDays),
	})
	if err != nil || found != 1 {
		t.Fatal(found, err)
	}
	clock.set(now.Add(time.Hour))
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.send(t, owner, http.MethodPost, "/links/"+id+"/deactivate") }()
	f.blocked(t)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rec := <-done; rec.Code != http.StatusNoContent {
		t.Fatalf("deactivate = %d %s", rec.Code, rec.Body)
	}
	if d, a := f.dates(t, id); d != instant(&now) || a != instant(new(now.Add(ninetyDays))) {
		t.Errorf("deactivated %q, available %q, want the dates of the first", d, a)
	}
}
