package breakdown

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

var now = utc("2026-12-25T13:30:00Z")

// at returns a fixture whose rankings and series are read as of instant.
func at(t *testing.T, instant time.Time) *fixture {
	t.Helper()
	f := newFixture(t)
	f.module.now = func() time.Time { return instant }
	return f
}

// top is the ranking that counts must give: most visits first, the names by
// their bytes, which is by code point, the entry without a value after every
// name it ties with, and at most 10. The name "" is that entry.
func top(counts map[string]int) []string {
	names := slices.SortedFunc(maps.Keys(counts), func(a, b string) int {
		absentLast := func(s string) int {
			if s == "" {
				return 1
			}
			return 0
		}
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(absentLast(a), absentLast(b)), cmp.Compare(a, b))
	})
	out := []string{}
	for _, name := range names[:min(len(names), 10)] {
		out = append(out, cmp.Or(name, "-")+"="+strconv.Itoa(counts[name]))
	}
	return out
}

// numbered gives n names, the first with most visits.
func numbered(n int) map[string]int {
	counts := map[string]int{}
	for i := range n {
		counts[fmt.Sprintf("name-%02d", i)] = n - i
	}
	return counts
}

// tied gives the names, with the same visits each.
func tied(visits int, names ...string) map[string]int {
	counts := map[string]int{}
	for _, name := range names {
		counts[name] = visits
	}
	return counts
}

func merged(counts ...map[string]int) map[string]int {
	all := map[string]int{}
	for _, c := range counts {
		maps.Copy(all, c)
	}
	return all
}

// AC-DSH-03: each ranking has the 10 values of most visits, most first, with a
// fixed order for ties, and the visits without a value as one entry of their
// own, which takes one of the 10 places when it ranks.
func TestRankings(t *testing.T) {
	t.Parallel()
	f := at(t, now)
	long := strings.Repeat("a", 2040) + ".example"
	nine := numbered(9)
	for i, test := range []struct {
		name   string
		counts map[string]int
	}{
		{"no value", nil},
		{"one", map[string]int{"only": 3}},
		{"only without a value", map[string]int{"": 2}},
		{"ten", numbered(10)},
		{"eleven", numbered(11)},
		{"many", numbered(60)},
		{"without a value first", merged(numbered(11), map[string]int{"": 50})},
		{"without a value tenth", merged(nine, map[string]int{"": 1, "zz": 0})},
		{"without a value out", merged(numbered(10), map[string]int{"": 0})},
		{"without a value below the tenth", merged(tied(5, "a", "b", "c", "d", "e", "f", "g", "h", "i", "j"),
			map[string]int{"": 4})},
		{"tie at the tenth place", merged(tied(9, "p", "o", "n", "m", "l", "k", "j", "i", "h"),
			tied(1, "d", "c", "b", "a"))},
		{"tie with the entry without a value", merged(tied(9, "p", "o", "n", "m", "l", "k", "j", "i", "h"),
			tied(1, "z", ""))},
		// By code point: upper case before lower case, and accents last,
		// whatever the collation of the database.
		{"all tied", tied(2, "b", "B", "a", "A", "_", "é", "e", "f", "Ω", "日本.jp", "z", "ü.de", "")},
		{"long and not ASCII", map[string]int{long: 3, long + "b": 3, "bücher.example": 2, "😀.example": 2}},
	} {
		id := f.link(t, owner, fmt.Sprintf("Rank%03d", i))
		for name, visits := range test.counts {
			if visits == 0 {
				continue
			}
			value := &name
			if name == "" {
				// Half with an empty value and half with none: one entry.
				value = nil
				f.visit(t, id, now.Add(-time.Hour), visits/2, all(ptr("")))
				visits -= visits / 2
			}
			f.visit(t, id, now.Add(-time.Hour), visits, all(value))
		}
		counts := maps.Clone(test.counts)
		maps.DeleteFunc(counts, func(_ string, visits int) bool { return visits == 0 })
		want := top(counts)
		answer := f.rankingsOf(t, owner, id)
		for list, got := range lists(answer) {
			if !slices.Equal(text(got), want) {
				t.Errorf("%s: %s = %v, want %v", test.name, list, text(got), want)
			}
		}
	}
}

// AC-DSH-03: the order written out, so that it does not rest on the oracle.
func TestTieOrder(t *testing.T) {
	t.Parallel()
	f := at(t, now)
	id := f.link(t, owner, "TiedKey")
	// The collation of the test database compares bytes, as COLLATE "C" does.
	// A linguistic one on the columns shows that the order does not come from
	// the database.
	for _, column := range []string{"referrer_domain", "browser", "os", "device"} {
		if _, err := f.db.Pool.Exec(t.Context(),
			"ALTER TABLE access_events ALTER COLUMN "+column+` TYPE text COLLATE "und-x-icu"`); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"é", "", "b", "Z", "a", "y", "x", "w", "v", "u", "t"} {
		f.visit(t, id, now, 1, all(&name))
	}
	f.visit(t, id, now, 2, all(ptr("zz")))
	want := []string{"zz=2", "Z=1", "a=1", "b=1", "t=1", "u=1", "v=1", "w=1", "x=1", "y=1"}
	for range 3 {
		for list, got := range lists(f.rankingsOf(t, owner, id)) {
			if !slices.Equal(text(got), want) {
				t.Errorf("%s = %v, want %v", list, text(got), want)
			}
		}
	}
}

// AC-DSH-03: each ranking counts its own column, and a visit without one value
// still counts in the other three.
func TestColumns(t *testing.T) {
	t.Parallel()
	f := at(t, now)
	id := f.link(t, owner, "Columns")
	f.visit(t, id, now, 3, values{ptr("example.org"), ptr("Chrome"), ptr("Linux"), ptr("Desktop")})
	f.visit(t, id, now, 2, values{nil, ptr("Safari"), ptr("iOS"), ptr("Mobile")})
	f.visit(t, id, now, 1, values{ptr("example.net"), ptr("Chrome"), nil, nil})

	want := `{"browsers":[{"name":"Chrome","visits":4},{"name":"Safari","visits":2}],` +
		`"devices":[{"name":"Desktop","visits":3},{"name":"Mobile","visits":2},{"visits":1}],` +
		`"operatingSystems":[{"name":"Linux","visits":3},{"name":"iOS","visits":2},{"visits":1}],` +
		`"referrerDomains":[{"name":"example.org","visits":3},{"visits":2},{"name":"example.net","visits":1}]}`
	var answer, expected any
	f.get(t, owner, id+"/metrics/rankings", &answer)
	mustUnmarshal(t, want, &expected)
	if fmt.Sprint(answer) != fmt.Sprint(expected) {
		t.Errorf("rankings = %v, want %v", answer, expected)
	}
}

// AC-DSH-03: with no visits every ranking is an empty array, never null.
func TestNoVisits(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "Nothing")

	want := "{\"browsers\":[],\"devices\":[],\"operatingSystems\":[],\"referrerDomains\":[]}\n"
	if body := f.send(t, owner, id+"/metrics/rankings").Body.String(); body != want {
		t.Errorf("rankings = %s, want %s", body, want)
	}
}

// AC-DSH-03: the window is that of the series, 30 calendar days in UTC up to
// the end of the current hour, so a ranking that is not cut adds up to it.
// Older partitions, and visits of other links, do not count.
func TestWindow(t *testing.T) {
	t.Parallel()
	zone := time.FixedZone("elsewhere", -(3*60+30)*60)
	for name, test := range map[string]struct{ now, first string }{
		"midnight":          {"2026-12-25T00:00:00Z", "2026-11-26T00:00:00Z"},
		"end of a day":      {"2026-12-25T23:59:59.999999Z", "2026-11-26T00:00:00Z"},
		"middle of an hour": {"2026-12-25T13:30:00Z", "2026-11-26T00:00:00Z"},
		"new year":          {"2027-01-05T10:00:00.5Z", "2026-12-07T00:00:00Z"},
		"end of February":   {"2028-03-01T05:59:59.999999Z", "2028-02-01T00:00:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			now, first := utc(test.now), utc(test.first)
			end := now.Truncate(time.Hour).Add(time.Hour)
			f := newFixture(t)
			f.module.now = func() time.Time { return now.In(zone) }
			id := f.link(t, owner, "Windows")
			another := f.link(t, owner, "Another")

			for visit, instant := range map[string]time.Time{
				"a": first, "b": first.Add(time.Microsecond), "c": end.Add(-time.Microsecond),
			} {
				f.visit(t, id, instant, 1, all(&visit))
			}
			for visit, instant := range map[string]time.Time{
				"before": first.Add(-time.Microsecond), "old": first.AddDate(0, 0, -15),
				"end": end, "after": end.Add(time.Microsecond),
			} {
				f.visit(t, id, instant, 1, all(&visit))
			}
			f.visit(t, another, first.Add(time.Hour), 5, all(ptr("elsewhere")))

			answer := f.rankingsOf(t, owner, id)
			want := []string{"a=1", "b=1", "c=1"}
			for list, got := range lists(answer) {
				if !slices.Equal(text(got), want) {
					t.Errorf("%s = %v, want %v", list, text(got), want)
				}
			}
		})
	}
}

// AC-DSH-03: over the same instant, a ranking that is not cut adds up to the
// series, the visits without a value included. The clock of the series belongs
// to its package, so this one runs on the real time, and starts again if the
// hour turns.
func TestAgreesWithTheSeries(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for attempt := range 3 {
		id := f.link(t, owner, "Agrees"+strconv.Itoa(attempt))
		now := time.Now()
		f.module.now = func() time.Time { return now }
		first, end := metrics.WindowStart(now), now.UTC().Truncate(time.Hour).Add(time.Hour)
		for _, instant := range []time.Time{
			first.Add(-time.Microsecond), first, first.Add(time.Microsecond),
			end.Add(-time.Microsecond), end, end.Add(time.Microsecond),
		} {
			f.visit(t, id, instant, 1, all(ptr("named")))
			f.visit(t, id, instant, 1, all(nil))
		}

		answer := f.rankingsOf(t, owner, id)
		var series metrics.TimeSeries
		f.get(t, owner, id+"/metrics/timeseries?interval=hour", &series)
		if time.Now().UTC().Truncate(time.Hour).Add(time.Hour) != end {
			continue
		}
		var total int64
		for _, point := range series.Points {
			total += point.Visits
		}
		if total != 6 {
			t.Errorf("the series has %d visits, want 6", total)
		}
		for list, got := range lists(answer) {
			if !slices.Equal(text(got), []string{"named=3", "-=3"}) {
				t.Errorf("%s = %v, want 3 named and 3 without", list, text(got))
			}
		}
		return
	}
	t.Fatal("the hour turned in every attempt")
}

// AC-DSH-03: the four rankings of one answer describe the same visits, even with
// events arriving during the read.
func TestOneReadOfTheVisits(t *testing.T) {
	t.Parallel()
	f := at(t, now)
	id := f.link(t, owner, "Arrives")
	f.visit(t, id, now, 20000, all(ptr("first")))

	ctx, cancel := context.WithCancel(t.Context())
	var writer sync.WaitGroup
	var failure error
	writer.Go(func() {
		for ctx.Err() == nil {
			_, err := f.db.Pool.Exec(ctx, `
				INSERT INTO access_events (occurred_at, id, link_id, referrer, user_agent,
					referrer_domain, browser, os, device)
				VALUES ($1, uuidv7(), $2, '', '', 'next', 'next', 'next', 'next')`, now, id)
			if err != nil && ctx.Err() == nil {
				failure = err
				return
			}
		}
	})
	defer writer.Wait()
	defer cancel()

	seen := map[int64]bool{}
	for range 40 {
		totals := map[int64]bool{}
		for _, got := range lists(f.rankingsOf(t, owner, id)) {
			var total int64
			for _, entry := range got {
				total += entry.Visits
			}
			totals[total], seen[total] = true, true
		}
		if len(totals) != 1 {
			t.Fatalf("the rankings of one answer add up to %v", slices.Collect(maps.Keys(totals)))
		}
	}
	cancel()
	writer.Wait()
	if failure != nil {
		t.Fatal(failure)
	}
	if len(seen) < 2 {
		t.Error("no event arrived during the reads")
	}
}

// AC-LNK-12: the link of another account, an ID that no link has and a text that
// is no ID are answered exactly as the route of the link answers them. Without a
// session the answer is 401, and another host does not serve the route.
func TestOwnerOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	mine := f.link(t, owner, "Private")
	f.visit(t, mine, time.Now(), 1, all(ptr("secret")))

	want := f.send(t, other, mine)
	if want.Code != http.StatusNotFound || !strings.Contains(want.Body.String(), `"not_found"`) {
		t.Fatalf("the link of another account = %d %s", want.Code, want.Body)
	}
	for _, request := range []struct{ account, id string }{
		{other, mine}, {owner, absent}, {owner, "not-a-uuid"},
		{owner, strings.ReplaceAll(mine, "-", "")}, {owner, "%7B" + mine + "%7D"},
	} {
		got := f.send(t, request.account, request.id+"/metrics/rankings")
		if got.Code != want.Code || got.Body.String() != want.Body.String() ||
			!maps.EqualFunc(got.Header(), want.Header(), slices.Equal) {
			t.Errorf("%s = %d %v %s, want %d %v %s", request.id,
				got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
		}
	}
	if rec := f.send(t, "", mine+"/metrics/rankings"); rec.Code != http.StatusUnauthorized {
		t.Errorf("no session = %d, want 401", rec.Code)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/links/"+mine+"/metrics/rankings", nil)
	req.Host = "s.localhost:8151"
	req.Header.Set(accountHeader, owner)
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("another host = %d %s, want the 404 of no route", rec.Code, rec.Body)
	}
}

// AC-DSH-03: an expired or deactivated link keeps its metrics.
func TestEndedLinksKeepTheirRankings(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	past := time.Now().Add(-time.Hour)
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: owner, Key: "Expired", ExpiresAt: &past})
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: owner, Key: "Stopped", DeactivatedAt: &past})
	for _, key := range []string{"Expired", "Stopped"} {
		id := f.id(t, "key", key)
		f.visit(t, id, time.Now().Add(-2*time.Hour), 1, all(&key))
		if got := text(f.rankingsOf(t, owner, id).Browsers); !slices.Equal(got, []string{key + "=1"}) {
			t.Errorf("%s: browsers = %v", key, got)
		}
	}
}

// AC-ALI-06: an alias that another account takes over shows each owner the
// visits of their own link only.
func TestReusedAlias(t *testing.T) {
	t.Parallel()
	f := at(t, now)
	ended := now.AddDate(0, 0, -91)
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: owner, Alias: "reused", DeactivatedAt: &ended})
	old := f.id(t, "alias", "reused")
	f.visit(t, old, now.Add(-48*time.Hour), 2, all(ptr("old")))
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: other, Alias: "reused"})
	reused := f.id(t, "alias", "reused")

	check := func(account, id string, want ...string) {
		t.Helper()
		for list, got := range lists(f.rankingsOf(t, account, id)) {
			if !slices.Equal(text(got), append([]string{}, want...)) {
				t.Errorf("%s = %v, want %v", list, text(got), want)
			}
		}
	}
	check(other, reused)
	f.visit(t, reused, now.Add(-time.Hour), 1, all(ptr("new")))
	check(other, reused, "new=1")
	check(owner, old, "old=2")
	for account, id := range map[string]string{other: old, owner: reused} {
		if rec := f.send(t, account, id+"/metrics/rankings"); rec.Code != http.StatusNotFound {
			t.Errorf("the link of the other owner = %d, want 404", rec.Code)
		}
	}
}
