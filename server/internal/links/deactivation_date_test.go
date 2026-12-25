package links_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
)

// object is a link as the API writes it, to tell an absent field from a null one.
type object map[string]any

// details is what the details and the list answer for a link, which must be the
// same.
func (f *fixture) details(t *testing.T, id string) object {
	t.Helper()
	var detail object
	rec := f.send(t, owner, http.MethodGet, "/links/"+id)
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("read = %d %s", rec.Code, rec.Body)
	}
	var page struct{ Items []object }
	rec = f.send(t, owner, http.MethodGet, "/links?limit=100")
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	for _, listed := range page.Items {
		if listed["id"] == id {
			if !maps.Equal(listed, detail) {
				t.Errorf("listed %v\nread %v", listed, detail)
			}
			return detail
		}
	}
	t.Fatalf("%s is not listed", id)
	return nil
}

// checkDeactivation compares the status of a link and its date of deactivation,
// "" for a link that must not have the field at all, not even as null.
func checkDeactivation(t *testing.T, link object, status links.LinkStatus, date string) {
	t.Helper()
	got, present := link["deactivatedAt"]
	if link["status"] != string(status) || present != (date != "") || present && got != date {
		t.Errorf("status %v, deactivatedAt %v (present: %t), want %s and %q", link["status"], got, present, status, date)
	}
}

// AC-LNK-11, AC-RED-06: in each order of an expiration and a deactivation,
// creation, the list and the details agree. Only a deactivated link has the date
// of its deactivation, that of the first one.
func TestDeactivationDate(t *testing.T) {
	t.Parallel()
	const µs = time.Microsecond
	for name, test := range map[string]struct {
		// Both from the creation of the link. 0 is no expiration.
		expiresIn, deactivatedAfter time.Duration
		status                      links.LinkStatus
	}{
		"without expiration":           {0, time.Hour, links.LinkStatusDeactivated},
		"deactivated before it":        {24 * time.Hour, time.Hour, links.LinkStatusDeactivated},
		"deactivated just before it":   {time.Hour, time.Hour - µs, links.LinkStatusDeactivated},
		"deactivated at it":            {time.Hour, time.Hour, links.LinkStatusExpired},
		"deactivated after it expired": {time.Hour, 2 * time.Hour, links.LinkStatusExpired},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			clock := f.clock()
			body := `{"destination":"https://example.com/","alias":"dated"}`
			if test.expiresIn != 0 {
				body = `{"destination":"https://example.com/","alias":"dated","expiresAt":"` +
					now.Add(test.expiresIn).Format(time.RFC3339Nano) + `"}`
			}
			rec := f.request(t, http.MethodPost, "app.localhost", "/api/v1/links", "application/json", body)
			var created object
			if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated {
				t.Fatalf("create = %d %s", rec.Code, rec.Body)
			}
			checkDeactivation(t, created, links.LinkStatusActive, "")
			id, _ := created["id"].(string)
			if got := f.details(t, id); !maps.Equal(got, created) {
				t.Errorf("created %v\nread %v", created, got)
			}

			// A clock out of UTC, and finer than what is stored.
			deactivatedAt := now.Add(test.deactivatedAfter)
			clock.set(deactivatedAt.Add(time.Nanosecond).In(time.FixedZone("ahead", 13*3600)))
			f.deactivate(t, id)
			date := ""
			if test.status == links.LinkStatusDeactivated {
				date = deactivatedAt.UTC().Format(time.RFC3339Nano)
			}
			checkDeactivation(t, f.details(t, id), test.status, date)

			// A repeat, also after the expiration has passed, changes neither.
			clock.set(now.Add(100 * 24 * time.Hour))
			f.deactivate(t, id)
			checkDeactivation(t, f.details(t, id), test.status, date)
		})
	}
}

// AC-LNK-09, AC-LNK-11: deactivations at once leave one date, which every read
// answers from then on.
func TestDeactivationDateOfSimultaneousRequests(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	clock := f.clock()
	id := f.claim(t, "together", "https://example.com/", time.Time{}).link.Id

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
	seen := make(chan any, 50)
	for range 50 {
		wg.Go(func() {
			<-start
			if rec := f.send(t, owner, http.MethodPost, "/links/"+id+"/deactivate"); rec.Code != http.StatusNoContent {
				t.Errorf("deactivate = %d %s", rec.Code, rec.Body)
			}
			var link object
			rec := f.send(t, owner, http.MethodGet, "/links/"+id)
			if err := json.Unmarshal(rec.Body.Bytes(), &link); err != nil {
				t.Errorf("read = %d %s", rec.Code, rec.Body)
			}
			seen <- link["deactivatedAt"]
		})
	}
	close(start)
	wg.Wait()
	stored, _ := f.dates(t, id)
	for range 50 {
		if got := <-seen; got != stored {
			t.Errorf("read %v after its deactivation, want %q", got, stored)
		}
	}
	checkDeactivation(t, f.details(t, id), links.LinkStatusDeactivated, stored)
}

// AC-LNK-11: a link deactivated before the API answered the date has it at once.
func TestDeactivationDateOfAStoredLink(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	at := now.Add(-48 * time.Hour)
	linkstest.Insert(t, f.db.Pool, linkstest.Link{Owner: owner, Key: "oldlink", DeactivatedAt: &at})
	id := f.page(t, owner, "").Items[0].Id
	checkDeactivation(t, f.details(t, id), links.LinkStatusDeactivated, at.UTC().Format(time.RFC3339Nano))
}
