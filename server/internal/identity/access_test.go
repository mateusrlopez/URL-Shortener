package identity

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

func newRequest(t testing.TB, method, path, body string) *http.Request {
	t.Helper()
	return httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
}

func record(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

// AC-AUT-04: the access token carries account and session, is signed with
// HS256 and works for 15 minutes.
func TestAccessTokenLastsFifteenMinutes(t *testing.T) {
	a, b := twoInstances(t)
	a.signedUp(t, person)
	s := sessionOf(t, a.logIn(t, person, password))

	var claims jwt.MapClaims
	parsed, _, err := jwt.NewParser().ParseUnverified(s.access.Value, &claims)
	if err != nil {
		t.Fatal(err)
	}
	want := jwt.MapClaims{
		"sub": a.text(t, "SELECT id::text FROM users"),
		"sid": a.text(t, "SELECT id::text FROM sessions"),
		"iat": float64(issued.Unix()),
		"exp": float64(issued.Add(15 * time.Minute).Unix()),
	}
	for name, value := range want {
		if claims[name] != value {
			t.Errorf("%s = %v, want %v", name, claims[name], value)
		}
	}
	if len(claims) != len(want) || parsed.Method.Alg() != "HS256" {
		t.Errorf("claims = %v with %s", claims, parsed.Method.Alg())
	}

	b.clock.Set(issued.Add(15*time.Minute - time.Microsecond))
	wantStatus(t, b.account(t, s.access), http.StatusOK)
	b.clock.Set(issued.Add(15 * time.Minute))
	wantProblem(t, b.account(t, s.access), http.StatusUnauthorized, problem.ProblemCodeUnauthenticated)
}

// AC-AUT-15: a missing, expired or forged access token gets 401. Each forged
// one differs from a token that works in one way only.
func TestForgedAccessTokens(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	user := in.text(t, "SELECT id::text FROM users")
	sessionID := in.text(t, "SELECT id::text FROM sessions")

	claims := func(change func(jwt.MapClaims)) jwt.MapClaims {
		c := jwt.MapClaims{"sub": user, "sid": sessionID, "exp": issued.Add(time.Minute).Unix()}
		if change != nil {
			change(c)
		}
		return c
	}
	sign := func(method jwt.SigningMethod, key any, c jwt.MapClaims) string {
		token, err := jwt.NewWithClaims(method, c).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	secret := []byte(testJWTSecret)
	without := func(claim string) string {
		return sign(jwt.SigningMethodHS256, secret, claims(func(c jwt.MapClaims) { delete(c, claim) }))
	}
	with := func(claim string, value any) string {
		return sign(jwt.SigningMethodHS256, secret, claims(func(c jwt.MapClaims) { c[claim] = value }))
	}
	cookie := func(value string) *http.Cookie { return &http.Cookie{Name: accessCookie, Value: value} }

	wantStatus(t, in.account(t, cookie(sign(jwt.SigningMethodHS256, secret, claims(nil)))), http.StatusOK)

	parts := strings.Split(s.access.Value, ".")
	otherPayload := base64.RawURLEncoding.EncodeToString([]byte(
		`{"sub":"` + user + `","sid":"` + sessionID + `","exp":9999999999}`))
	for name, token := range map[string]string{
		"algorithm none":  sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, claims(nil)),
		"HS384":           sign(jwt.SigningMethodHS384, secret, claims(nil)),
		"HS512":           sign(jwt.SigningMethodHS512, secret, claims(nil)),
		"another secret":  sign(jwt.SigningMethodHS256, []byte(strings.Repeat("x", 32)), claims(nil)),
		"no expiration":   without("exp"),
		"expired":         with("exp", issued.Unix()),
		"expiration text": with("exp", "tomorrow"),
		"no account":      without("sub"),
		"no session":      without("sid"),
		"not an account":  with("sub", "someone"),
		"not a session":   with("sid", "something"),
		"not before":      with("nbf", issued.Add(time.Hour).Unix()),
		"changed payload": parts[0] + "." + otherPayload + "." + parts[2],
		"no signature":    parts[0] + "." + parts[1] + ".",
		"two parts":       parts[0] + "." + parts[1],
		"not a token":     "something",
		"empty":           "",
		"a refresh token": s.refresh.Value,
	} {
		t.Run(name, func(t *testing.T) {
			wantProblem(t, in.account(t, cookie(token)), http.StatusUnauthorized, problem.ProblemCodeUnauthenticated)
		})
	}
	t.Run("no cookie", func(t *testing.T) {
		wantProblem(t, in.send(t, http.MethodGet, accountPath, ""), http.StatusUnauthorized, problem.ProblemCodeUnauthenticated)
	})
}
