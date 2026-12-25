package summary

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
)

// AC-DSH-01: the total and the last visit since creation, and for a link with
// no visits a total of 0 and no lastVisitAt at all.
func TestSummary(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "Summary")

	if body := f.send(t, owner, id+"/metrics/summary").Body.String(); body != "{\"totalVisits\":0}\n" {
		t.Errorf("no visits = %s", body)
	}
	f.visit(t, id, utc("2026-03-02T10:00:00Z"), utc("2026-05-06T23:59:59.999999Z"), utc("2026-04-01T00:00:00Z"))
	f.visit(t, f.link(t, owner, "Another"), utc("2026-12-01T00:00:00Z"))

	want := "{\"lastVisitAt\":\"2026-05-06T23:59:59.999999Z\",\"totalVisits\":3}\n"
	if body := f.send(t, owner, id+"/metrics/summary").Body.String(); body != want {
		t.Errorf("summary = %s, want %s", body, want)
	}
}

// AC-DSH-01, AC-EVT-10: the totals stay after every partition is removed, and
// the series has nothing left.
func TestTotalsOutliveTheEvents(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "Removed")
	now := utc("2026-12-25T12:00:00Z")
	f.module.now = func() time.Time { return now }
	f.visit(t, id, now, now.AddDate(0, 0, -3))

	lock, err := store.New(f.db.Pool).LockPartitions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release(t.Context())
	partitions, err := lock.Partitions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, partition := range partitions {
		if removed, err := lock.DropPartition(t.Context(), partition); err != nil || !removed {
			t.Fatalf("drop %s = %v, %v", partition.Name, removed, err)
		}
	}

	got := f.summaryOf(t, owner, id)
	if got.TotalVisits != 2 || got.LastVisitAt == nil || !got.LastVisitAt.Equal(now) {
		t.Errorf("summary = %+v, want 2 visits, the last at %s", got, now)
	}
	if points := f.seriesOf(t, owner, id, "day"); len(points) != 30 || total(points) != 0 {
		t.Errorf("series = %d points with %d visits, want 30 with none", len(points), total(points))
	}
}

// AC-LNK-12, AC-DSH-01, AC-DSH-02: the link of another account, an ID that no
// link has and a text that is no ID are answered exactly as the route of the
// link answers them, whatever the parameters.
func TestNotFoundIsThatOfTheLinks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	mine := f.link(t, owner, "Private")
	f.visit(t, mine, time.Now())

	want := f.send(t, other, mine)
	if want.Code != http.StatusNotFound || !strings.Contains(want.Body.String(), `"not_found"`) {
		t.Fatalf("the link of another account = %d %s", want.Code, want.Body)
	}
	for _, request := range []struct{ account, id string }{
		{other, mine},
		{owner, absent},
		{owner, "not-a-uuid"},
		{owner, strings.ReplaceAll(mine, "-", "")},
		{owner, "%7B" + mine + "%7D"},
	} {
		for _, view := range []string{
			"/metrics/summary", "/metrics/timeseries?interval=day", "/metrics/timeseries?interval=hour",
			"/metrics/timeseries?interval=week", "/metrics/timeseries",
		} {
			got := f.send(t, request.account, request.id+view)
			if got.Code != want.Code || got.Body.String() != want.Body.String() ||
				!maps.EqualFunc(got.Header(), want.Header(), slices.Equal) {
				t.Errorf("%s%s = %d %v %s, want %d %v %s", request.id, view,
					got.Code, got.Header(), got.Body, want.Code, want.Header(), want.Body)
			}
		}
	}
	// The ID is read in any case, as the links read it.
	if got := f.summaryOf(t, owner, strings.ToUpper(mine)); got.TotalVisits != 1 {
		t.Errorf("upper case ID = %+v", got)
	}
}

// AC-LNK-12: without a session the answer is 401, and another host does not
// serve the routes.
func TestSessionAndHost(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "Hosted7")

	for _, view := range []string{"/metrics/summary", "/metrics/timeseries?interval=day"} {
		if rec := f.send(t, "", id+view); rec.Code != http.StatusUnauthorized {
			t.Errorf("no session %s = %d, want 401", view, rec.Code)
		}
		for _, elsewhere := range []string{"s.localhost:8150", "127.0.0.1", "other.localhost"} {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/links/"+id+view, nil)
			req.Host = elsewhere
			req.Header.Set(accountHeader, owner)
			rec := httptest.NewRecorder()
			f.mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "not_found") {
				t.Errorf("%s%s = %d %s, want the 404 of no route", elsewhere, view, rec.Code, rec.Body)
			}
		}
	}
}

// AC-DSH-01, AC-DSH-02: an expired or deactivated link keeps its metrics.
func TestEndedLinksKeepTheirMetrics(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	past := time.Now().Add(-time.Hour)
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: owner, Key: "Expired", ExpiresAt: &past})
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: owner, Key: "Stopped", DeactivatedAt: &past})
	for _, key := range []string{"Expired", "Stopped"} {
		id := f.id(t, "key", key)
		f.visit(t, id, time.Now().Add(-2*time.Hour))
		if got := f.summaryOf(t, owner, id); got.TotalVisits != 1 {
			t.Errorf("%s: summary = %+v", key, got)
		}
		if got := total(f.seriesOf(t, owner, id, "hour")); got != 1 {
			t.Errorf("%s: series has %d visits, want 1", key, got)
		}
	}
}

// AC-ALI-06: an alias that another account takes over shows each owner the
// visits of their own link only, and the new one starts from zero.
func TestReusedAlias(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	now := utc("2026-12-25T12:30:00Z")
	f.module.now = func() time.Time { return now }

	ended := now.AddDate(0, 0, -91)
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: owner, Alias: "reused", DeactivatedAt: &ended})
	old := f.id(t, "alias", "reused")
	f.visit(t, old, now.Add(-48*time.Hour), now.Add(-47*time.Hour))

	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: other, Alias: "reused"})
	reused := f.id(t, "alias", "reused")
	if reused == old {
		t.Fatal("the alias was not taken over")
	}
	check := func(account, id string, want int64) {
		t.Helper()
		if got := f.summaryOf(t, account, id).TotalVisits; got != want {
			t.Errorf("total = %d, want %d", got, want)
		}
		for _, interval := range []string{"day", "hour"} {
			if got := total(f.seriesOf(t, account, id, interval)); got != want {
				t.Errorf("visits by %s = %d, want %d", interval, got, want)
			}
		}
	}
	check(other, reused, 0)
	check(owner, old, 2)

	f.visit(t, reused, now.Add(-time.Hour))
	check(other, reused, 1)
	check(owner, old, 2)
	for account, id := range map[string]string{other: old, owner: reused} {
		if rec := f.send(t, account, id+"/metrics/summary"); rec.Code != http.StatusNotFound {
			t.Errorf("the link of the other owner = %d, want 404", rec.Code)
		}
	}
}

// AC-DSH-02: interval is required, given once, and hour or day.
func TestInterval(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "Intervl")

	for _, query := range []string{
		"", "?interval=", "?interval=week", "?interval=Day", "?interval=day&interval=day",
		"?interval=day&interval=hour", "?Interval=day", "?interval=day;", "?interval=%zz",
	} {
		rec := f.send(t, owner, id+"/metrics/timeseries"+query)
		want := "{\"code\":\"invalid_request\",\"status\":400,\"title\":\"Bad Request\"}\n"
		if rec.Code != http.StatusBadRequest || rec.Body.String() != want ||
			rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%q = %d %s", query, rec.Code, rec.Body)
		}
	}
}

// AC-DSH-02: 30 calendar days in UTC, today included, oldest first, with no
// gap, ending at the current hour or day. The sessions of the database are in
// another time zone, and so is the clock.
func TestSeries(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	zone := time.FixedZone("elsewhere", -(3*60+30)*60)

	for i, test := range []struct {
		name, now, first string
		hours            int
	}{
		{"midnight", "2026-12-25T00:00:00Z", "2026-11-26T00:00:00Z", 697},
		{"end of a day", "2026-12-25T23:59:00Z", "2026-11-26T00:00:00Z", 720},
		{"middle of an hour", "2026-12-25T13:30:00Z", "2026-11-26T00:00:00Z", 710},
		{"new year", "2027-01-05T10:00:00.5Z", "2026-12-07T00:00:00Z", 707},
		{"end of February", "2028-03-01T05:59:59.999999Z", "2028-02-01T00:00:00Z", 702},
	} {
		now, first := utc(test.now), utc(test.first)
		end := now.Truncate(time.Hour).Add(time.Hour)
		f.module.now = func() time.Time { return now.In(zone) }

		id := f.link(t, owner, "Series"+string(rune('A'+i)))
		empty := f.seriesOf(t, owner, id, "hour")
		if len(empty) != test.hours || total(empty) != 0 {
			t.Errorf("%s: no visits = %d points, %d visits", test.name, len(empty), total(empty))
		}

		yesterday := now.Truncate(24*time.Hour).AddDate(0, 0, -1)
		inside := []time.Time{
			first, first.Add(time.Microsecond), end.Add(-time.Microsecond),
			// Slightly ahead of the clock, within its hour.
			now.Add(end.Sub(now) / 2),
			yesterday, yesterday.Add(24*time.Hour - time.Microsecond),
		}
		outside := []time.Time{first.Add(-time.Microsecond), first.AddDate(0, 0, -5), end, end.Add(time.Microsecond)}
		f.visit(t, id, slices.Concat(inside, outside)...)

		for interval, step := range map[string]time.Duration{"hour": time.Hour, "day": 24 * time.Hour} {
			length := test.hours
			if interval == "day" {
				length = 30
			}
			points := f.seriesOf(t, owner, id, interval)
			if len(points) != length {
				t.Errorf("%s by %s: %d points, want %d", test.name, interval, len(points), length)
				continue
			}
			for n, point := range points {
				start := first.Add(time.Duration(n) * step)
				var want int64
				for _, at := range inside {
					if !at.Before(start) && at.Before(start.Add(step)) {
						want++
					}
				}
				if !point.Start.Equal(start) || point.Visits != want {
					t.Errorf("%s by %s: point %d = %s %d, want %s %d",
						test.name, interval, n, point.Start, point.Visits, start, want)
				}
			}
			if got := total(points); got != int64(len(inside)) {
				t.Errorf("%s by %s: %d visits, want %d", test.name, interval, got, len(inside))
			}
		}
		// The total is of the link since creation, not of the window.
		if got := f.summaryOf(t, owner, id).TotalVisits; got != int64(len(inside)+len(outside)) {
			t.Errorf("%s: total = %d", test.name, got)
		}

		body := f.send(t, owner, id+"/metrics/timeseries?interval=day").Body.String()
		if want := `{"start":"` + test.first + `",`; !strings.Contains(body, want) || strings.Contains(body, "+") {
			t.Errorf("%s: the starts are not in UTC: %.200s", test.name, body)
		}
	}
}

// AC-DSH-02: one visit is in one hour and one day.
func TestOneVisit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	now := utc("2026-12-25T13:30:00Z")
	f.module.now = func() time.Time { return now }
	id := f.link(t, owner, "OneOnly")
	f.visit(t, id, utc("2026-12-10T21:45:00Z"))

	for interval, start := range map[string]string{"hour": "2026-12-10T21:00:00Z", "day": "2026-12-10T00:00:00Z"} {
		var found []string
		for _, point := range f.seriesOf(t, owner, id, interval) {
			if point.Visits != 0 {
				found = append(found, point.Start.Format(time.RFC3339)+" "+string(rune('0'+point.Visits)))
			}
		}
		if !slices.Equal(found, []string{start + " 1"}) {
			t.Errorf("by %s = %v", interval, found)
		}
	}
}
