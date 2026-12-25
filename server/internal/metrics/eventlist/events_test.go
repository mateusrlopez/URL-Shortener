package eventlist

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
)

// insert stores events of the link, creating their partitions. An event
// without an ID gets a random one, and its link is id.
func (f *fixture) insert(t *testing.T, id string, events ...store.Event) {
	t.Helper()
	s := store.New(f.db.Pool)
	lock, err := s.LockPartitions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release(t.Context())

	var link pgtype.UUID
	if err := link.Scan(id); err != nil {
		t.Fatal(err)
	}
	for i := range events {
		if _, err := lock.CreatePartitions(t.Context(), events[i].At); err != nil {
			t.Fatal(err)
		}
		if events[i].ID == ([16]byte{}) {
			if _, err := rand.Read(events[i].ID[:]); err != nil {
				t.Fatal(err)
			}
		}
		events[i].LinkID = link.Bytes
	}
	result, err := s.Insert(t.Context(), events)
	if err != nil || result.Inserted != len(events) {
		t.Fatalf("insert = %+v, %v, want %d", result, err, len(events))
	}
}

// visit stores an event at each instant. Its referrer names the event, so that
// the answers tell the visits apart.
func (f *fixture) visit(t *testing.T, id, name string, at ...time.Time) {
	t.Helper()
	events := make([]store.Event, len(at))
	for i, instant := range at {
		events[i] = store.Event{At: instant, Referrer: fmt.Sprintf("https://%s-%d.example/", name, i)}
	}
	f.insert(t, id, events...)
}

// page asks for one page of the list, with query, which starts with "?".
func (f *fixture) page(t *testing.T, account, id, query string) metrics.EventPage {
	t.Helper()
	rec := f.send(t, account, id+"/metrics/events"+query)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("events%s = %d %s", query, rec.Code, rec.Body)
	}
	var answer metrics.EventPage
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Items == nil || strings.Contains(rec.Body.String(), `"nextCursor":null`) {
		t.Fatalf("events%s = %s", query, rec.Body)
	}
	return answer
}

// names are the referrer domains of a page, which visit made distinct.
func names(page metrics.EventPage) []string {
	out := make([]string, len(page.Items))
	for i, event := range page.Items {
		out[i] = *event.ReferrerDomain
	}
	return out
}

// walk reads the pages from after, a cursor or empty, to the last one. No page
// but the first may be empty, and every other one is full.
func (f *fixture) walk(t *testing.T, id string, limit int, after string) (events []metrics.Event) {
	t.Helper()
	cursor := after
	for {
		query := fmt.Sprintf("?limit=%d", limit)
		if cursor != "" {
			query += "&cursor=" + cursor
		}
		page := f.page(t, owner, id, query)
		events = append(events, page.Items...)
		if page.NextCursor == nil {
			if len(page.Items) == 0 && cursor != "" {
				t.Fatal("empty last page")
			}
			return events
		}
		if len(page.Items) != limit {
			t.Fatalf("page of %d items with a next one, limit %d", len(page.Items), limit)
		}
		cursor = *page.NextCursor
	}
}

// once fails if an event is in the list more than once, or if the list is not
// newest first. It returns the names.
func once(t *testing.T, events []metrics.Event) map[string]bool {
	t.Helper()
	seen := map[string]bool{}
	for i, event := range events {
		name := *event.ReferrerDomain
		if seen[name] {
			t.Errorf("%s is repeated", name)
		}
		seen[name] = true
		if i > 0 && event.OccurredAt.After(events[i-1].OccurredAt) {
			t.Errorf("%s at %s is after the one before", name, event.OccurredAt)
		}
	}
	return seen
}

var start = utc("2026-12-20T12:00:00Z")

func minutes(n int) []time.Time {
	at := make([]time.Time, n)
	for i := range at {
		at[i] = start.Add(time.Duration(i) * time.Minute)
	}
	return at
}

// AC-DSH-04: each visit has its time, masked IP, referrer domain, browser,
// operating system and device, and a value that the visit lacks is absent.
func TestFields(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "Fields1")
	f.insert(t, id,
		store.Event{
			At: utc("2026-12-20T12:00:00.123456Z"), IP: netip.MustParseAddr("203.0.113.7"),
			Referrer:  "https://www.News.example:8443/a?secret=1",
			UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:130.0) Gecko/20100101 Firefox/130.0",
		},
		store.Event{At: utc("2026-12-20T11:00:00Z")})

	want := `{"items":[{"browser":"Firefox","device":"Desktop","maskedIp":"203.0.113.x",` +
		`"occurredAt":"2026-12-20T12:00:00.123456Z","operatingSystem":"Windows","referrerDomain":"news.example"},` +
		`{"maskedIp":"x","occurredAt":"2026-12-20T11:00:00Z"}]}`
	var got, expected any
	rec := f.send(t, owner, id+"/metrics/events")
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprint(expected) {
		t.Errorf("answer = %s, want %s", rec.Body, want)
	}
}

// AC-DSH-04: pages of 0 visits, 1, exactly one page, one more and several.
func TestPages(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for i, test := range []struct{ visits, limit, pages int }{
		{0, 5, 1}, {1, 5, 1}, {5, 5, 1}, {6, 5, 2}, {23, 5, 5}, {3, 1, 3}, {101, 100, 2},
	} {
		id := f.link(t, owner, fmt.Sprintf("Pages%02d", i))
		if test.visits > 0 {
			f.visit(t, id, "v", minutes(test.visits)...)
		}
		events := f.walk(t, id, test.limit, "")
		if len(once(t, events)) != test.visits {
			t.Errorf("%+v: %d visits", test, len(events))
		}
		pages, cursor := 1, f.page(t, owner, id, fmt.Sprintf("?limit=%d", test.limit)).NextCursor
		for cursor != nil {
			pages++
			cursor = f.page(t, owner, id, fmt.Sprintf("?limit=%d&cursor=%s", test.limit, *cursor)).NextCursor
		}
		if pages != test.pages {
			t.Errorf("%+v: %d pages", test, pages)
		}
	}
}

// AC-DSH-04: the page has 20 visits by default and 1 to 100 as asked. Anything
// else is 400, as is a cursor that no page gave.
func TestParameters(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "Params1")
	f.visit(t, id, "v", minutes(101)...)

	for query, want := range map[string]int{"": 20, "?limit=1": 1, "?limit=100": 100, "?other=1": 20} {
		if got := len(f.page(t, owner, id, query).Items); got != want {
			t.Errorf("%s = %d items, want %d", query, got, want)
		}
	}

	cursor := *f.page(t, owner, id, "").NextCursor
	tooLate := cursorEncoding.EncodeToString([]byte{0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	negative := cursorEncoding.EncodeToString([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	for _, query := range []string{
		"limit=0", "limit=101", "limit=-1", "limit=%2B5", "limit=1.5", "limit=ten", "limit=", "limit",
		"limit=4294967297", "limit=5&limit=5", "limit=5&limit=200", "cursor=", "cursor", "cursor=abc",
		"cursor=" + cursor[:len(cursor)-1], "cursor=" + cursor + "A", "cursor=" + cursor + "%0A",
		"cursor=" + cursor[:len(cursor)-1] + "%0A", "cursor=" + strings.Repeat("!", len(cursor)),
		"cursor=" + cursor + "&cursor=" + cursor, "cursor=" + tooLate, "cursor=" + negative, "%zz",
	} {
		rec := f.send(t, owner, id+"/metrics/events?"+query)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_request"`) {
			t.Errorf("%s = %d %s, want 400", query, rec.Code, rec.Body)
		}
	}
}

// AC-DSH-04: the cursor keeps the microseconds and the ID, and nothing else.
func TestCursor(t *testing.T) {
	t.Parallel()
	want := position{at: utc("2026-12-20T12:00:00.123456Z"), id: [16]byte{1, 2, 3, 15: 16}}
	got, ok := parseCursor(want.cursor())
	if !ok || got != want {
		t.Errorf("cursor = %+v %t, want %+v", got, ok, want)
	}
	data, err := cursorEncoding.DecodeString(want.cursor())
	if err != nil || len(data) != 24 {
		t.Errorf("cursor has %d bytes, %v", len(data), err)
	}
}

// AC-DSH-04, AC-LNK-12: a cursor is only a position. One of another link, of the
// same account or not, pages the link of the route and shows nothing of the
// other.
func TestCursorOfAnotherLink(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	mine := f.link(t, owner, "Mine001")
	second := f.link(t, owner, "Mine002")
	theirs := f.link(t, other, "Theirs1")
	f.visit(t, mine, "mine", minutes(4)...)
	f.visit(t, second, "second", minutes(10)[8:]...)
	f.visit(t, theirs, "theirs", minutes(3)...)

	// After every visit of mine, and before all but the oldest two of theirs.
	newer := *f.page(t, owner, second, "?limit=1").NextCursor
	older := *f.page(t, other, theirs, "?limit=1").NextCursor
	for cursor, want := range map[string]int{newer: 4, older: 2} {
		for name := range once(t, f.page(t, owner, mine, "?cursor="+cursor).Items) {
			if !strings.HasPrefix(name, "mine-") {
				t.Errorf("another link shows: %s", name)
			}
		}
		if got := len(f.page(t, owner, mine, "?cursor="+cursor).Items); got < want {
			t.Errorf("%d visits, want at least %d", got, want)
		}
	}
}

// AC-DSH-04: visits that arrive between two pages repeat and skip no row. One
// stored late comes in a later page if it is older than what was read, and
// otherwise when the list is read again.
func TestVisitsBetweenPages(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "Between")
	f.visit(t, id, "old", minutes(10)...)

	first := f.page(t, owner, id, "?limit=4") // minutes 9 to 6
	f.visit(t, id, "new", start.Add(time.Hour))
	f.visit(t, id, "late-newer", start.Add(7*time.Minute+30*time.Second))
	f.visit(t, id, "late-older", start.Add(2*time.Minute+30*time.Second), start.AddDate(0, 0, -3))

	rest := f.walk(t, id, 4, *first.NextCursor)
	seen := once(t, append(first.Items, rest...))
	for i := range 10 {
		if !seen[fmt.Sprintf("old-%d.example", i)] {
			t.Errorf("old-%d is skipped", i)
		}
	}
	for name, want := range map[string]bool{
		"late-older-0.example": true, "late-older-1.example": true,
		"new-0.example": false, "late-newer-0.example": false,
	} {
		if seen[name] != want {
			t.Errorf("%s in the list: %t, want %t", name, seen[name], want)
		}
	}
	if got := len(once(t, f.walk(t, id, 4, ""))); got != 14 {
		t.Errorf("read again: %d visits, want 14", got)
	}
}

// AC-DSH-04: visits of the same microsecond are ordered by ID, and pages that
// end among them repeat and skip none. Neighbors one microsecond away keep
// their place.
func TestSameMicrosecond(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "SameUs1")
	at := utc("2026-12-20T12:00:00.000500Z")
	same := make([]time.Time, 250)
	for i := range same {
		same[i] = at
	}
	f.visit(t, id, "same", same...)
	f.visit(t, id, "near", at.Add(-time.Microsecond), at.Add(time.Microsecond))

	for _, limit := range []int{1, 7, 100} {
		events := f.walk(t, id, limit, "")
		if got := len(once(t, events)); got != 252 || len(events) != 252 {
			t.Errorf("limit %d: %d rows, %d visits, want 252", limit, len(events), got)
		}
	}

	rows, err := f.db.Pool.Query(t.Context(),
		"SELECT referrer_domain FROM access_events ORDER BY occurred_at DESC, id DESC")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	events := f.walk(t, id, 100, "")
	for i := 0; rows.Next(); i++ {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		if *events[i].ReferrerDomain != name {
			t.Fatalf("row %d = %s, want %s: not by time and ID", i, *events[i].ReferrerDomain, name)
		}
	}
}

// AC-DSH-04: pages cross midnight and partitions, the list has visits older
// than 30 days that are still stored, and a partition removed between two pages
// is no error.
func TestPartitions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "Parts01")
	midnight := utc("2026-12-20T00:00:00Z")
	f.visit(t, id, "v", midnight.AddDate(0, 0, -45), midnight.AddDate(0, 0, -44),
		midnight.Add(-time.Microsecond), midnight, midnight.Add(time.Microsecond))

	for _, limit := range []int{1, 2, 3} {
		if got := len(once(t, f.walk(t, id, limit, ""))); got != 5 {
			t.Errorf("limit %d: %d visits, want 5", limit, got)
		}
	}

	first := f.page(t, owner, id, "?limit=3")
	drop := func(day string) {
		if _, err := f.db.Pool.Exec(t.Context(), "DROP TABLE access_events_"+day); err != nil {
			t.Fatal(err)
		}
	}
	drop("20261105")
	rest := f.page(t, owner, id, "?limit=1&cursor="+*first.NextCursor)
	if got := names(rest); len(got) != 1 || got[0] != "v-1.example" || rest.NextCursor != nil {
		t.Errorf("after a removed partition = %v %v", got, rest.NextCursor)
	}
	// Everything left after the position is gone: the page is empty.
	drop("20261106")
	empty := f.page(t, owner, id, "?cursor="+*first.NextCursor)
	if len(empty.Items) != 0 || empty.NextCursor != nil {
		t.Errorf("page of a removed partition = %+v", empty)
	}
}

// AC-DSH-04: the first page is not bounded by the present time: a visit that the
// clock of another instance put slightly ahead is listed.
func TestVisitAheadOfTheClock(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "Ahead01")
	f.visit(t, id, "ahead", time.Now().Add(time.Minute))
	if got := names(f.page(t, owner, id, "")); len(got) != 1 {
		t.Errorf("first page = %v, want the visit ahead of the clock", got)
	}
}

// AC-LNK-12: the link of another account, an unknown ID and an invalid one get
// the same answer, and no session is 401. An expired or deactivated link keeps
// its list.
func TestOwner(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	past := start
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: owner, Key: "Ended01", DeactivatedAt: &past})
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: owner, Key: "Ended02", ExpiresAt: &past})
	for _, key := range []string{"Ended01", "Ended02"} {
		id := f.id(t, "key", key)
		f.visit(t, id, "v", start.Add(-time.Hour))
		if got := len(f.page(t, owner, id, "").Items); got != 1 {
			t.Errorf("%s: %d visits, want 1", key, got)
		}
	}

	theirs := f.link(t, other, "Theirs2")
	f.visit(t, theirs, "secret", start)
	var answers []*httptest.ResponseRecorder
	for _, id := range []string{theirs, absent, "not-an-id"} {
		answers = append(answers, f.send(t, owner, id+"/metrics/events"),
			// The owner check comes before the parameters.
			f.send(t, owner, id+"/metrics/events?limit=0"))
	}
	for _, rec := range answers {
		if rec.Code != http.StatusNotFound || rec.Body.String() != answers[0].Body.String() ||
			!strings.Contains(rec.Body.String(), `"not_found"`) {
			t.Errorf("= %d %s, want the same 404", rec.Code, rec.Body)
		}
	}
	if rec := f.send(t, "", theirs+"/metrics/events"); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session = %d, want 401", rec.Code)
	}
}

// AC-ALI-06: whoever takes an alias again sees none of the visits of the link
// before, also with a cursor of its list.
func TestReusedAlias(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	past := start
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: other, Alias: "reused", DeactivatedAt: &past})
	old := f.id(t, "alias", "reused")
	f.visit(t, old, "before", minutes(3)...)
	cursor := *f.page(t, other, old, "?limit=1").NextCursor

	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: owner, Alias: "reused"})
	id := f.id(t, "alias", "reused")
	for _, query := range []string{"", "?cursor=" + cursor} {
		if page := f.page(t, owner, id, query); len(page.Items) != 0 {
			t.Errorf("%s shows %v", query, names(page))
		}
	}
	if rec := f.send(t, owner, old+"/metrics/events"); rec.Code != http.StatusNotFound {
		t.Errorf("the link before = %d, want 404", rec.Code)
	}
}
