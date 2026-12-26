package identity

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

// The routes of api/openapi.yaml that change state. The last two belong to the
// links module, and are refused before any route matches.
var stateChanging = [][2]string{
	{http.MethodPost, signUpPath},
	{http.MethodPost, verifyPathAPI},
	{http.MethodPost, resendPath},
	{http.MethodPost, loginPath},
	{http.MethodPost, refreshPath},
	{http.MethodPost, logoutPath},
	{http.MethodPost, "/api/v1/auth/password-recovery"},
	{http.MethodPost, "/api/v1/auth/password-reset"},
	{http.MethodPut, "/api/v1/account/password"},
	{http.MethodPut, namePath},
	{http.MethodPost, "/api/v1/links"},
	{http.MethodPost, "/api/v1/links/an-id/deactivate"},
}

// AC-AUT-12: a request that changes state and comes from another origin gets
// 403. The instance is addressed as app.localhost:8130.
func TestRequestsFromAnotherOrigin(t *testing.T) {
	in := newInstance(t, nil)
	refused := map[string]map[string]string{
		"another site":            {"Origin": "http://evil.example", "Sec-Fetch-Site": "cross-site"},
		"the redirect domain":     {"Origin": "http://s.localhost:8130", "Sec-Fetch-Site": "same-site"},
		"another port":            {"Origin": "http://app.localhost:9999", "Sec-Fetch-Site": "same-site"},
		"another site, no fetch":  {"Origin": "http://evil.example"},
		"redirect, no fetch":      {"Origin": "http://s.localhost:8130"},
		"another port, no fetch":  {"Origin": "http://app.localhost:9999"},
		"no port, no fetch":       {"Origin": "http://app.localhost"},
		"an opaque origin":        {"Origin": "null"},
		"fetch metadata only":     {"Sec-Fetch-Site": "cross-site"},
		"same host as fetch says": {"Origin": "http://app.localhost:8130", "Sec-Fetch-Site": "cross-site"},
	}
	allowed := map[string]map[string]string{
		"same origin":           {"Origin": "http://app.localhost:8130", "Sec-Fetch-Site": "same-origin"},
		"same origin, no fetch": {"Origin": "http://app.localhost:8130"},
		"typed by the person":   {"Sec-Fetch-Site": "none"},
		"no headers":            nil,
	}
	for _, route := range stateChanging {
		method, path := route[0], route[1]
		for name, header := range refused {
			got := in.do(t, method, path, "{}", header)
			t.Run(path+" "+name, func(t *testing.T) {
				wantProblem(t, got, http.StatusForbidden, problem.ProblemCodeOriginNotAllowed)
				if len(got.header.Values("Set-Cookie")) != 0 {
					t.Errorf("Set-Cookie = %q", got.header.Values("Set-Cookie"))
				}
			})
		}
		for name, header := range allowed {
			if got := in.do(t, method, path, "{}", header); got.status == http.StatusForbidden {
				t.Errorf("%s %s, %s = 403", method, path, name)
			}
		}
	}
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		got := in.do(t, method, "/api/v1/anything", "", refused["another site"])
		wantProblem(t, got, http.StatusForbidden, problem.ProblemCodeOriginNotAllowed)
	}
	// Reading changes nothing.
	wantProblem(t, in.do(t, http.MethodGet, accountPath, "", refused["another site"]),
		http.StatusUnauthorized, problem.ProblemCodeUnauthenticated)
	// The refusal is recorded under its route.
	if !strings.Contains(in.logs.String(), `"route":"app.localhost/api/v1/auth/logout","status":403`) {
		t.Error("the refused request has no route in the log")
	}
}

// AC-AUT-12: a refused request has no effect.
func TestRefusedOriginChangesNothing(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	other := map[string]string{"Origin": "http://evil.example", "Content-Type": "application/json"}

	wantStatus(t, in.do(t, http.MethodPost, logoutPath, "", other, s.refresh), http.StatusForbidden)
	wantStatus(t, in.do(t, http.MethodPost, refreshPath, "", other, s.refresh), http.StatusForbidden)
	wantStatus(t, in.do(t, http.MethodPost, signUpPath,
		`{"firstName":"A","lastName":"B","email":"other@example.com","password":"`+password+`"}`, other), http.StatusForbidden)
	wantStatus(t, in.do(t, http.MethodPut, namePath, `{"firstName":"Evil","lastName":"Twin"}`, other, s.access),
		http.StatusForbidden)
	if got := in.text(t, "SELECT first_name || ' ' || last_name FROM users"); got != firstName+" "+lastName {
		t.Errorf("name = %q after a request from another origin", got)
	}
	if n := in.count(t, "SELECT count(*) FROM refresh_tokens WHERE used_at IS NULL"); n != 1 {
		t.Errorf("unused tokens = %d, want 1", n)
	}
	if n := in.count(t, "SELECT count(*) FROM sessions WHERE revoked_at IS NULL"); n != 1 {
		t.Errorf("live sessions = %d, want 1", n)
	}
	if n := in.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("accounts = %d, want 1", n)
	}
}
