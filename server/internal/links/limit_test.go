package links_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/ratelimit"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/redis"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

const (
	otherAccount = "0190b3c4-0000-7000-8000-000000000002"
	validBody    = `{"destination":"https://example.com/"}`
)

// newLimiter is the real limiter of one instance, with the limit of creation
// that these settings give, counted in the Redis at addr.
func newLimiter(t testing.TB, addr, requests, window string) links.Limiter {
	t.Helper()
	return newLoggedLimiter(t, addr, requests, window, slog.New(slog.DiscardHandler), time.Second)
}

func newLoggedLimiter(t testing.TB, addr, requests, window string, logger *slog.Logger, timeout time.Duration) links.Limiter {
	t.Helper()
	// The settings without a default, and those of the limit.
	env := map[string]string{
		"DATABASE_URL":             "postgres://u:p@localhost:5432/db",
		"REDIS_CACHE_ADDR":         "localhost:6379",
		"REDIS_STATE_ADDR":         "localhost:6380",
		"JWT_SECRET":               "a fictitious secret of at least 32 bytes",
		"BLOCKLIST_FILE":           "blocklist.txt",
		"RATE_LIMIT_LINK_REQUESTS": requests,
		"RATE_LIMIT_LINK_WINDOW":   window,
	}
	cfg, err := config.Load(func(name string) (string, bool) { v, ok := env[name]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(config.Redis{Addr: addr, PoolSize: 10, Timeout: timeout})
	t.Cleanup(func() { _ = client.Close() })
	return ratelimit.New(client, timeout, 100, logger).
		With(ratelimit.Rule{Limit: cfg.RateLimit.LinkRequests, Window: cfg.RateLimit.LinkWindow})
}

// refusing refuses everything with its wait.
type refusing time.Duration

func (r refusing) Allow(context.Context, string, string) (time.Duration, bool) {
	return time.Duration(r), false
}

// send asks mux for a link as an account, from an address.
func send(mux http.Handler, account, ip string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/links", body)
	req.Host = "app.localhost"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(accountHeader, account)
	req.Header.Set("X-Real-IP", ip)
	req.RemoteAddr = ip + ":4000"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func (f *fixture) send(account, body string) *httptest.ResponseRecorder {
	return send(f.mux, account, "192.0.2.1", strings.NewReader(body))
}

func wantStatus(t testing.TB, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Errorf("answer = %d %s, want %d", rec.Code, rec.Body, status)
	}
}

// wantLimited checks the answer of the contract and returns its Retry-After.
func wantLimited(t testing.TB, rec *httptest.ResponseRecorder) int {
	t.Helper()
	wantStatus(t, rec, http.StatusTooManyRequests)
	var p struct {
		Title, Code string
		Status      int
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Code != "rate_limited" ||
		p.Status != http.StatusTooManyRequests || p.Title != "Too Many Requests" {
		t.Errorf("body = %s", rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Errorf("Content-Type = %q", got)
	}
	seconds, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if err != nil || seconds < 1 {
		t.Errorf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
	return seconds
}

// unread fails the test if anything reads it.
type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the body of a refused request was read")
	return 0, io.EOF
}

// AC-LIM-02, AC-LIM-03: 20 requests are accepted and the 21st is refused,
// before its body and any query, storing nothing. The window slides: waiting
// what Retry-After says is enough, a moment less than the window is not, and
// refused requests do not count.
func TestCreationLimitWindow(t *testing.T) {
	t.Parallel()
	const window = 6 * time.Second
	f := newFixtureWith(t, newLimiter(t, testkit.RedisState(t).Addr, "20", window.String()))

	before := time.Now()
	wantStatus(t, f.send(owner, validBody), http.StatusCreated)
	after := time.Now()
	time.Sleep(2500 * time.Millisecond)
	for range 19 {
		wantStatus(t, f.send(owner, validBody), http.StatusCreated)
	}

	calls := f.accounts.verifications.Load()
	asked := time.Now()
	seconds := wantLimited(t, send(f.mux, owner, "192.0.2.1", unread{t}))
	// The first leaves the window between these two, rounded up.
	least := before.Add(window).Sub(time.Now())
	most := after.Add(window).Sub(asked)
	if s := time.Duration(seconds) * time.Second; s < least || s >= most+time.Second {
		t.Errorf("Retry-After = %d, want the wait, from %s to %s, rounded up", seconds, least, most)
	}
	for range 30 {
		wantLimited(t, f.send(owner, `{"destination":"https://example.com/","alias":"refused-alias"}`))
	}
	if got := f.accounts.verifications.Load(); got != calls {
		t.Errorf("refused requests asked %d times whether the account is verified", got-calls)
	}
	if n, claims := f.count(t), f.claims(t); n != 20 || claims != 0 {
		t.Errorf("stored %d links and %d claims, want 20 and none", n, claims)
	}

	time.Sleep(time.Until(before.Add(window - 500*time.Millisecond)))
	wantLimited(t, f.send(owner, validBody))
	time.Sleep(time.Until(asked.Add(time.Duration(seconds) * time.Second)))
	wantStatus(t, f.send(owner, validBody), http.StatusCreated)
	// Only the first has left: the window slides.
	wantLimited(t, f.send(owner, validBody))
}

// AC-LIM-03: Retry-After is in whole seconds, rounded up.
func TestCreationRetryAfterRoundsUp(t *testing.T) {
	t.Parallel()
	for wait, want := range map[time.Duration]int{
		time.Microsecond:               1,
		time.Second:                    1,
		time.Second + time.Microsecond: 2,
		time.Hour:                      3600,
	} {
		mux := http.NewServeMux()
		_, err := links.Register(mux, nil, discardLogger(), &accounts{}, refusing(wait),
			links.Settings{AppURL: appURL, ShortURL: shortURL})
		if err != nil {
			t.Fatal(err)
		}
		if got := wantLimited(t, send(mux, owner, "192.0.2.1", unread{t})); got != want {
			t.Errorf("Retry-After of %s = %d, want %d", wait, got, want)
		}
	}
}

// AC-LIM-02: there is no module without a limiter.
func TestNoModuleWithoutALimiter(t *testing.T) {
	t.Parallel()
	m, err := links.Register(http.NewServeMux(), nil, discardLogger(), &accounts{}, nil,
		links.Settings{AppURL: appURL, ShortURL: shortURL})
	if m != nil || err == nil {
		t.Errorf("Register without a limiter = %v, %v; want an error", m, err)
	}
}

// AC-LIM-02: an accepted request counts whatever its answer. One without a
// session does not.
func TestEveryAnswerCounts(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, newLimiter(t, testkit.RedisState(t).Addr, "6", "1h"))
	const taken = `{"destination":"https://example.com/","alias":"taken-alias"}`

	f.accounts.anonymous = true
	for range 10 {
		wantStatus(t, f.send(owner, validBody), http.StatusUnauthorized)
	}
	f.accounts.anonymous = false

	wantStatus(t, f.send(owner, taken), http.StatusCreated)
	wantStatus(t, f.send(owner, taken), http.StatusConflict)
	wantStatus(t, f.send(owner, "{"), http.StatusBadRequest)
	wantStatus(t, f.send(owner, `{"destination":"ftp://example.com/"}`), http.StatusUnprocessableEntity)
	f.accounts.verified = false
	wantStatus(t, f.send(owner, validBody), http.StatusForbidden)
	f.accounts.verified = true
	f.module.SetKeys(func() (string, error) { return "bad", nil })
	wantStatus(t, f.send(owner, validBody), http.StatusInternalServerError)

	wantLimited(t, f.send(owner, validBody))
}

// AC-LIM-02: the limit follows the account, not the address.
func TestCreationLimitFollowsTheAccount(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, newLimiter(t, testkit.RedisState(t).Addr, "3", "1h"))
	from := func(account, ip string) *httptest.ResponseRecorder {
		return send(f.mux, account, ip, strings.NewReader("{"))
	}
	for _, ip := range []string{"192.0.2.1", "192.0.2.2", "2001:db8::1"} {
		wantStatus(t, from(owner, ip), http.StatusBadRequest)
	}
	wantLimited(t, from(owner, "198.51.100.9"))
	// Another account at an address already used.
	for range 3 {
		wantStatus(t, from(otherAccount, "192.0.2.1"), http.StatusBadRequest)
	}
	wantLimited(t, from(otherAccount, "192.0.2.1"))
}

// AC-LIM-02: the redirect and the other methods and paths are not limited, with
// the limit used up.
func TestOnlyCreationIsLimited(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, newLimiter(t, testkit.RedisState(t).Addr, "1", "1h"))
	got := f.create(t, "https://example.com/kept")
	if got.status != http.StatusCreated {
		t.Fatalf("status = %d", got.status)
	}
	wantLimited(t, f.send(owner, validBody))
	for range 30 {
		if status, _ := f.location(t, *got.link.Key); status != http.StatusFound {
			t.Fatalf("redirect = %d, want 302", status)
		}
	}
	for _, test := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/links"},
		{http.MethodGet, "/api/v1/links/" + got.link.Id},
		{http.MethodPost, "/api/v1/links/" + got.link.Id + "/deactivate"},
	} {
		rec := f.request(t, test.method, "app.localhost", test.path, "application/json", "")
		if rec.Code == http.StatusTooManyRequests {
			t.Errorf("%s %s = 429", test.method, test.path)
		}
	}
}

// instanceOn serves a module of its own over the database of f.
func (f *fixture) instanceOn(t *testing.T, limiter links.Limiter) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	_, err := links.Register(mux, f.db.Pool, discardLogger(), &accounts{verified: true}, limiter,
		links.Settings{AppURL: appURL, ShortURL: shortURL})
	if err != nil {
		t.Fatal(err)
	}
	return mux
}

// burst sends 50 requests of the account at once, spread over the instances,
// and returns how many were accepted. All the others are refused.
func burst(t *testing.T, account string, instances ...*http.ServeMux) int {
	t.Helper()
	var accepted atomic.Int64
	var all sync.WaitGroup
	start := make(chan struct{})
	for i := range 50 {
		all.Go(func() {
			<-start
			rec := send(instances[i%len(instances)], account, "192.0.2.1", strings.NewReader("{"))
			switch rec.Code {
			case http.StatusBadRequest:
				accepted.Add(1)
			case http.StatusTooManyRequests:
			default:
				t.Errorf("answer = %d %s", rec.Code, rec.Body)
			}
		})
	}
	close(start)
	all.Wait()
	return int(accepted.Load())
}

// AC-LIM-02, AC-LIM-04: of 50 requests at once, exactly 20 are accepted, on one
// instance and on two that share redis-state.
func TestConcurrentCreationRequests(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	addr := testkit.RedisState(t).Addr
	one := f.instanceOn(t, newLimiter(t, addr, "20", "1h"))
	two := f.instanceOn(t, newLimiter(t, addr, "20", "1h"))
	for round := range 5 {
		account := fmt.Sprintf("0190b3c4-0000-7000-8000-%012d", 100+round)
		if got := burst(t, account, one); got != 20 {
			t.Errorf("one instance: %d accepted, want 20", got)
		}
		account = fmt.Sprintf("0190b3c4-0000-7000-8000-%012d", 200+round)
		if got := burst(t, account, one, two); got != 20 {
			t.Errorf("two instances: %d accepted, want 20", got)
		}
	}
}

// AC-LIM-02, AC-LIM-04, AC-OPS-05: with redis-state stopped, or accepting
// connections and never answering, each instance applies the limit in its own
// memory and creation goes on. When it returns, the count is shared again, under
// the scope of creation and the ID of the account. No log names either of them,
// or the address of Redis.
func TestCreationLimitWithoutRedis(t *testing.T) {
	t.Parallel()
	for name, outage := range map[string]struct {
		begin, end func(*testkit.Outage, testing.TB)
	}{
		"stopped":         {(*testkit.Outage).Stop, (*testkit.Outage).Start},
		"never answering": {(*testkit.Outage).Pause, (*testkit.Outage).Resume},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			state := testkit.DedicatedRedisState(t)
			log := &logBuffer{}
			instance := func() *http.ServeMux {
				logger := slog.New(slog.NewTextHandler(log, nil))
				return f.instanceOn(t, newLoggedLimiter(t, state.Addr, "20", "1h", logger, 200*time.Millisecond))
			}
			one, two := instance(), instance()
			wantStatus(t, send(one, owner, "192.0.2.1", strings.NewReader(validBody)), http.StatusCreated)

			outage.begin(state.Outage, t)
			const down = "0190b3c4-0000-7000-8000-000000000300"
			for _, mux := range []*http.ServeMux{one, two} {
				for range 20 {
					wantStatus(t, send(mux, down, "192.0.2.1", strings.NewReader(validBody)), http.StatusCreated)
				}
				wantLimited(t, send(mux, down, "192.0.2.1", strings.NewReader(validBody)))
			}
			outage.end(state.Outage, t)

			// The clients connect again by themselves.
			shared := func(mux *http.ServeMux, account string) bool {
				send(mux, account, "192.0.2.1", strings.NewReader("{"))
				n, err := state.Client.Exists(t.Context(), "ratelimit:v1:link-creation:"+account).Result()
				return err == nil && n == 1
			}
			attempt := 0
			for _, mux := range []*http.ServeMux{one, two} {
				for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
					attempt++
					if shared(mux, fmt.Sprintf("0190b3c4-0000-7000-8000-%012d", 400+attempt)) {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("the count did not return to redis-state")
					}
				}
			}
			if got := burst(t, otherAccount, one, two); got != 20 {
				t.Errorf("after the return: %d accepted, want 20", got)
			}

			logs := log.String()
			if !strings.Contains(logs, "counting in the memory of this instance") {
				t.Errorf("the outage is not logged: %s", logs)
			}
			for _, secret := range []string{"0190b3c4", "ratelimit:", "link-creation", state.Addr} {
				if strings.Contains(logs, secret) {
					t.Errorf("the log has %q: %s", secret, logs)
				}
			}
		})
	}
}
