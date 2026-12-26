package identity

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/ratelimit"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/redis"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// sharedLimit is the real limit of the requirement, counted in redis-state.
func sharedLimit(t testing.TB, addr string) Limiter {
	t.Helper()
	client := redis.NewClient(config.Redis{Addr: addr, PoolSize: 10, Timeout: time.Second})
	t.Cleanup(func() { _ = client.Close() })
	return ratelimit.New(client, time.Second, 100, slog.New(slog.DiscardHandler)).
		With(ratelimit.Rule{Limit: 5, Window: 15 * time.Minute})
}

func limitedInstance(t testing.TB) *instance {
	t.Helper()
	db := testkit.Postgres(t)
	in := newInstanceWith(t.Context(), t, db.DSN, newSMTPServer(t, nil),
		sharedLimit(t, testkit.RedisState(t).Addr))
	in.pool = db.Pool
	return in
}

var limitedRoutes = []struct{ method, path, valid string }{
	{http.MethodPost, signUpPath, `{"firstName":"A","lastName":"B","email":"new@example.com","password":"` + password + `"}`},
	{http.MethodPost, verifyPathAPI, `{"token":"unknown"}`},
	{http.MethodPost, resendPath, `{"email":"new@example.com"}`},
	{http.MethodPost, loginPath, `{"firstName":"A","lastName":"B","email":"new@example.com","password":"` + password + `"}`},
	{http.MethodPost, "/api/v1/auth/password-recovery", `{"email":"new@example.com"}`},
	{http.MethodPost, "/api/v1/auth/password-reset", `{"token":"unknown","password":"` + password + `"}`},
	{http.MethodPut, "/api/v1/account/password", `{"currentPassword":"a","newPassword":"` + password + `"}`},
}

func from(ip string) map[string]string {
	return map[string]string{"Content-Type": "application/json", "X-Real-IP": ip}
}

// wantLimited checks the error of the contract and its Retry-After.
func wantLimited(t testing.TB, got response) {
	t.Helper()
	wantProblem(t, got, http.StatusTooManyRequests, problem.ProblemCodeRateLimited)
	seconds, err := strconv.Atoi(got.header.Get("Retry-After"))
	if err != nil || seconds < 890 || seconds > 900 {
		t.Errorf("Retry-After = %q, want close to 900", got.header.Get("Retry-After"))
	}
}

// accessCookieOf is a valid access token, of an account that need not exist: the
// session is checked by the token alone.
func (in *instance) accessCookieOf(t testing.TB) *http.Cookie {
	t.Helper()
	var account, session pgtype.UUID
	account.Valid, session.Valid = true, true
	token, err := in.module.newAccessToken(account, session, in.clock.Now())
	if err != nil {
		t.Fatalf("newAccessToken: %v", err)
	}
	return &http.Cookie{Name: accessCookie, Value: token}
}

// AC-LIM-01, AC-LIM-03: each of the seven routes accepts five requests of an IP,
// whatever their answer, and each is counted on its own. A refused request is
// answered before its body is read.
func TestLimitedRoutes(t *testing.T) {
	in := limitedInstance(t)
	// Only the password change asks for a session.
	session := in.accessCookieOf(t)
	for _, route := range limitedRoutes {
		t.Run(route.path, func(t *testing.T) {
			other := map[string]string{"Content-Type": "application/json", "Origin": "http://evil.example"}
			for range 10 {
				got := in.do(t, route.method, route.path, route.valid, other, session)
				wantStatus(t, got, http.StatusForbidden)
			}
			// Requests from another origin took nothing. Invalid ones count.
			for i, body := range []string{route.valid, "{", "{}", "", route.valid} {
				got := in.do(t, route.method, route.path, body, from("192.0.2.1"), session)
				if got.status == http.StatusTooManyRequests {
					t.Fatalf("request %d = 429", i+1)
				}
			}
			for _, body := range []string{route.valid, "{", strings.Repeat("x", maxBodyBytes+1)} {
				wantLimited(t, in.do(t, route.method, route.path, body, from("192.0.2.1"), session))
			}
			// Refused from another origin all the same.
			wantStatus(t, in.do(t, route.method, route.path, "{}", other, session), http.StatusForbidden)
			// Another IP has its own count.
			got := in.do(t, route.method, route.path, "{", from("198.51.100.9"), session)
			if got.status == http.StatusTooManyRequests {
				t.Error("another IP is limited too")
			}
		})
	}
}

// AC-LIM-01: a password change without a valid session is answered 401 and
// leaves the count as it was, before and after the limit is reached.
func TestPasswordChangeWithoutSessionDoesNotCount(t *testing.T) {
	in := limitedInstance(t)
	change := func(cookies ...*http.Cookie) response {
		t.Helper()
		return in.do(t, http.MethodPut, "/api/v1/account/password", "{", from("192.0.2.1"), cookies...)
	}
	session := in.accessCookieOf(t)
	in.clock.Set(issued.Add(-time.Hour))
	expired := in.accessCookieOf(t)
	in.clock.Set(issued)
	without := func() {
		t.Helper()
		for range 3 {
			for _, got := range []response{
				change(), change(&http.Cookie{Name: accessCookie, Value: "forged"}), change(expired),
			} {
				wantProblem(t, got, http.StatusUnauthorized, problem.ProblemCodeUnauthenticated)
			}
		}
	}
	without()
	for range 5 {
		wantStatus(t, change(session), http.StatusBadRequest)
	}
	wantLimited(t, change(session))
	without()
}

// AC-LIM-01: refresh, logout and the account are not limited.
func TestExemptRoutes(t *testing.T) {
	in := limitedInstance(t)
	for range 12 {
		wantStatus(t, in.do(t, http.MethodPost, refreshPath, "", nil), http.StatusUnauthorized)
		wantStatus(t, in.do(t, http.MethodPost, logoutPath, "", nil), http.StatusNoContent)
		wantStatus(t, in.do(t, http.MethodGet, accountPath, "", nil), http.StatusUnauthorized)
	}
}

// A refused request does nothing: no password is hashed, and no account made.
func TestRefusedRequestDoesNothing(t *testing.T) {
	in := limitedInstance(t)
	in.signedUp(t, "owner@example.com")
	owner := sessionOf(t, in.logIn(t, "owner@example.com", password))
	for range 4 {
		wantStatus(t, in.send(t, http.MethodPost, signUpPath, "{"), http.StatusBadRequest)
	}
	change := func(body string) response {
		t.Helper()
		return in.do(t, http.MethodPut, "/api/v1/account/password", body,
			map[string]string{"Content-Type": "application/json"}, owner.access)
	}
	for range 5 {
		wantStatus(t, change("{"), http.StatusBadRequest)
	}
	// No password can be computed: a request that tried would answer 503.
	for range cap(in.module.hasher.slots) {
		in.module.hasher.slots <- struct{}{}
	}
	wantLimited(t, in.signUp(t, person, password))
	wantLimited(t, change(jsonBody(t, map[string]any{"currentPassword": password, "newPassword": password + " new"})))
	if n := in.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("accounts = %d, want 1", n)
	}
}

// AC-LIM-04: two instances with one redis-state share the limit.
func TestLimitAcrossInstances(t *testing.T) {
	addr := testkit.RedisState(t).Addr
	db := testkit.Postgres(t)
	smtp := newSMTPServer(t, nil)
	one := newInstanceWith(t.Context(), t, db.DSN, smtp, sharedLimit(t, addr))
	two := newInstanceWith(t.Context(), t, db.DSN, smtp, sharedLimit(t, addr))
	for i := range 5 {
		wantStatus(t, []*instance{one, two}[i%2].send(t, http.MethodPost, loginPath, "{"), http.StatusBadRequest)
	}
	wantLimited(t, one.send(t, http.MethodPost, loginPath, "{"))
	wantLimited(t, two.send(t, http.MethodPost, loginPath, "{"))
}

// No header of the client but the one that NGINX sets says who it is.
func TestOtherHeadersDoNotChangeTheIP(t *testing.T) {
	in := limitedInstance(t)
	for i := range 6 {
		forged := fmt.Sprintf("203.0.113.%d", i)
		got := in.do(t, http.MethodPost, loginPath, "{", map[string]string{
			"Content-Type": "application/json", "X-Real-IP": "192.0.2.1",
			"X-Forwarded-For": forged, "Forwarded": "for=" + forged, "True-Client-IP": forged,
		})
		if (got.status == http.StatusTooManyRequests) != (i == 5) {
			t.Errorf("request %d = %d", i+1, got.status)
		}
	}
	// Without X-Real-IP, the address of the connection counts, not another
	// header.
	for i := range 6 {
		got := in.do(t, http.MethodPost, signUpPath, "{", map[string]string{
			"X-Forwarded-For": fmt.Sprintf("203.0.113.%d", i),
		})
		if (got.status == http.StatusTooManyRequests) != (i == 5) {
			t.Errorf("without X-Real-IP, request %d = %d", i+1, got.status)
		}
	}
}

func TestClientIP(t *testing.T) {
	const peer = "198.51.100.1:4000"
	for name, test := range map[string]struct {
		values []string
		remote string
		want   string
	}{
		"IPv4":                 {[]string{"192.0.2.1"}, peer, "192.0.2.1"},
		"IPv4 in IPv6":         {[]string{"::ffff:192.0.2.1"}, peer, "192.0.2.1"},
		"IPv4 in IPv6, in hex": {[]string{"::FFFF:C000:0201"}, peer, "192.0.2.1"},
		"IPv6":                 {[]string{"2001:db8::1"}, peer, "2001:db8::1"},
		"IPv6 written in full": {[]string{"2001:0DB8:0000:0000:0000:0000:0000:0001"}, peer, "2001:db8::1"},
		"IPv6 with a zone":     {[]string{"fe80::1%eth0"}, peer, "fe80::1"},
		"none":                 {nil, peer, "198.51.100.1"},
		"empty":                {[]string{""}, peer, "198.51.100.1"},
		"not an address":       {[]string{"unknown"}, peer, "198.51.100.1"},
		"a list":               {[]string{"192.0.2.1, 192.0.2.2"}, peer, "198.51.100.1"},
		"with a port":          {[]string{"192.0.2.1:80"}, peer, "198.51.100.1"},
		"two headers":          {[]string{"192.0.2.1", "192.0.2.2"}, peer, "198.51.100.1"},
		"mapped peer":          {nil, "[::ffff:198.51.100.1]:4000", "198.51.100.1"},
		"nothing usable":       {nil, "@", "unknown"},
	} {
		r := httptest.NewRequest(http.MethodPost, loginPath, nil)
		r.RemoteAddr = test.remote
		for _, v := range test.values {
			r.Header.Add("X-Real-IP", v)
		}
		if got := clientIP(r); got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
}

// Retry-After is in whole seconds, rounded up.
func TestRetryAfterRoundsUp(t *testing.T) {
	for wait, want := range map[time.Duration]string{
		time.Microsecond:               "1",
		time.Second:                    "1",
		time.Second + time.Microsecond: "2",
		15 * time.Minute:               "900",
	} {
		m := &Module{limiter: refusing(wait)}
		rec := httptest.NewRecorder()
		if !m.limited(rec, httptest.NewRequest(http.MethodPost, loginPath, nil), loginRoute) {
			t.Fatal("not limited")
		}
		if got := rec.Header().Get("Retry-After"); got != want {
			t.Errorf("Retry-After of %s = %s, want %s", wait, got, want)
		}
	}
}

// AC-LIM-03: the log of a refused request names its route and no address.
func TestRefusedRequestLog(t *testing.T) {
	in := limitedInstance(t)
	for range 6 {
		in.do(t, http.MethodPost, loginPath, "{", from("192.0.2.44"))
	}
	logs := in.logs.String()
	if !strings.Contains(logs, `"route":"app.localhost/api/v1/auth/login","status":429`) {
		t.Errorf("no line of the refusal: %s", logs)
	}
	if strings.Contains(logs, "192.0.2.44") || strings.Contains(logs, "ratelimit:") {
		t.Errorf("the log holds the address: %s", logs)
	}
}
