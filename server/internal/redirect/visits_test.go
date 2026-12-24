package redirect_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
	"github.com/mateusrlopez/URL-Shortener/server/internal/redirect"
)

type visit struct {
	link                        links.ID
	referrer, userAgent, realIP string
}

// visits keeps what the redirect records.
type visits struct {
	mu   sync.Mutex
	list []visit
}

func (v *visits) Record(link links.ID, referrer, userAgent, realIP string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.list = append(v.list, visit{link, referrer, userAgent, realIP})
}

func (v *visits) all() []visit {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]visit(nil), v.list...)
}

// fixed answers every address with the same target or error.
type fixed struct {
	target links.Target
	err    error
}

func (f fixed) ResolveKey(context.Context, string) (links.Target, error)   { return f.target, f.err }
func (f fixed) ResolveAlias(context.Context, string) (links.Target, error) { return f.target, f.err }

// AC-EVT-01, AC-RED-10: a GET answered with 302 records one visit of the link,
// by key or by alias. HEAD records none.
func TestOnlyGETThatRedirectsIsAVisit(t *testing.T) {
	db := testkit.Postgres(t)
	past := time.Now().Add(-time.Hour)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "visit01"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "visited"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "expired", ExpiresAt: &past})
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "stopped", DeactivatedAt: &past})
	recorded := &visits{}
	s := serveRecording(t, links.NewStore(redirectPool(t, db.DSN, 4)), recorded, time.Now)

	want := 0
	for path, status := range map[string]int{
		"/visit01": 302, "/a/visited": 302, "/a/VISITED": 302,
		"/nothing": 404, "/a/nothing": 404, "/expired": 410, "/stopped": 410,
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if got := s.do(t, method, path).status; got != status {
				t.Errorf("%s %s = %d, want %d", method, path, got, status)
			}
			if method == http.MethodGet && status == http.StatusFound {
				want++
			}
			if got := len(recorded.all()); got != want {
				t.Errorf("after %s %s: %d visits, want %d", method, path, got, want)
			}
		}
	}
	for _, v := range recorded.all() {
		if v.link == (links.ID{}) {
			t.Error("a visit has no link")
		}
	}
}

// AC-EVT-01: a link that cannot be read, or whose destination cannot be sent,
// answers 503 and records nothing.
func TestUnavailableIsNotAVisit(t *testing.T) {
	for name, resolver := range map[string]fixed{
		"read failed":            {err: context.DeadlineExceeded},
		"unsendable destination": {target: links.Target{Destination: "https://example.com/\r\n"}},
	} {
		recorded := &visits{}
		s := serveRecording(t, resolver, recorded, time.Now)
		if got := s.do(t, http.MethodGet, "/abcdefg").status; got != http.StatusServiceUnavailable {
			t.Errorf("%s: status = %d, want 503", name, got)
		}
		if got := recorded.all(); len(got) != 0 {
			t.Errorf("%s: visits = %v", name, got)
		}
	}
}

// AC-EVT-01, AC-EVT-03: the visit has the headers as they came, and the address
// of X-Real-IP alone.
func TestVisitCarriesTheHeaders(t *testing.T) {
	recorded := &visits{}
	s := serveRecording(t, fixed{target: links.Target{Destination: "https://example.com/"}}, recorded, time.Now)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.url+"/abcdefg", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Referer", "https://from.example/\xff")
	req.Header.Set("User-Agent", "Googlebot/2.1")
	req.Header.Set("X-Real-IP", "192.0.2.7")
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	req.Header.Set("Forwarded", "for=203.0.113.9")
	res, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()

	want := visit{referrer: "https://from.example/\xff", userAgent: "Googlebot/2.1", realIP: "192.0.2.7"}
	if got := recorded.all(); len(got) != 1 || got[0] != want {
		t.Errorf("visits = %q, want %q", got, want)
	}
}

// AC-EVT-01: a redirect answered to a client that has already left is a visit.
func TestVisitOfAClientThatLeft(t *testing.T) {
	recorded := &visits{}
	ctx, leave := context.WithCancel(t.Context())
	leave()
	mux := http.NewServeMux()
	redirect.New(fixed{target: links.Target{Destination: "https://example.com/"}}, recorded, nil, time.Now).
		Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/abcdefg", nil))

	if rec.Code != http.StatusFound || len(recorded.all()) != 1 {
		t.Errorf("status = %d, visits = %d; want 302 and 1", rec.Code, len(recorded.all()))
	}
}
