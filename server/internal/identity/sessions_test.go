package identity

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

const person = "person@example.com"

// The cookies, as api/openapi.yaml describes them.
const (
	accessAttributes  = "; Path=/api/v1; Max-Age=900; HttpOnly; Secure; SameSite=Lax"
	refreshAttributes = "; Path=/api/v1/auth; Max-Age=604800; HttpOnly; Secure; SameSite=Lax"
)

var clearedCookies = []string{
	"access_token=; Path=/api/v1; Max-Age=0; HttpOnly; Secure; SameSite=Lax",
	"refresh_token=; Path=/api/v1/auth; Max-Age=0; HttpOnly; Secure; SameSite=Lax",
}

// AC-AUT-04 and AC-AUT-13: an account that did not verify its email logs in and
// gets both tokens in cookies only. The database holds a hash of the refresh
// token.
func TestLogIn(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)

	got := in.logIn(t, "  PERSON@Example.com ", password)
	s := sessionOf(t, got)
	want := []string{
		"access_token=" + s.access.Value + accessAttributes,
		"refresh_token=" + s.refresh.Value + refreshAttributes,
	}
	if cookies := got.header.Values("Set-Cookie"); !slices.Equal(cookies, want) {
		t.Errorf("Set-Cookie = %q, want %q", cookies, want)
	}
	if got.body != "" {
		t.Errorf("body = %q, want none", got.body)
	}
	// 32 bytes in base64.
	if len(s.refresh.Value) != 43 {
		t.Errorf("refresh token has %d characters, want 43", len(s.refresh.Value))
	}
	if n := in.count(t, "SELECT count(*) FROM refresh_tokens WHERE hash = $1 AND used_at IS NULL",
		hashToken(s.refresh.Value)); n != 1 {
		t.Errorf("tokens stored as the hash = %d, want 1", n)
	}
	for _, table := range []string{"sessions", "refresh_tokens"} {
		row := in.text(t, "SELECT "+table+"::text FROM "+table)
		if strings.Contains(row, s.refresh.Value) || strings.Contains(row, s.access.Value) {
			t.Errorf("%s holds a token: %s", table, row)
		}
	}
	if again := sessionOf(t, in.logIn(t, person, password)); again.refresh.Value == s.refresh.Value {
		t.Error("two logins gave the same refresh token")
	}
	if n := in.count(t, "SELECT count(*) FROM sessions"); n != 2 {
		t.Errorf("sessions = %d, want 2", n)
	}
}

// AC-AUT-03: an unknown email, a wrong password and a password too long to be
// anyone's get the same answer, and no session.
func TestLogInDoesNotSayWhetherTheAccountExists(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)

	wrong := in.logIn(t, person, "a wrong password")
	wantProblem(t, wrong, http.StatusUnauthorized, problem.ProblemCodeInvalidCredentials)
	for name, got := range map[string]response{
		"unknown email":           in.logIn(t, "unknown@example.com", password),
		"short password":          in.logIn(t, person, "short"),
		"long password":           in.logIn(t, person, strings.Repeat("a", maxPasswordLength+1)),
		"long, unknown email":     in.logIn(t, "unknown@example.com", strings.Repeat("a", maxPasswordLength+1)),
		"the account's and more":  in.logIn(t, person, password+strings.Repeat("a", maxPasswordLength)),
		"128 characters, unknown": in.logIn(t, "unknown@example.com", strings.Repeat("a", maxPasswordLength)),
	} {
		if visible(got) != visible(wrong) {
			t.Errorf("%s:\n%s\nwant\n%s", name, visible(got), visible(wrong))
		}
	}
	if len(wrong.header.Values("Set-Cookie")) != 0 {
		t.Errorf("Set-Cookie = %q", wrong.header.Values("Set-Cookie"))
	}
	if n := in.count(t, "SELECT count(*) FROM sessions"); n != 0 {
		t.Errorf("sessions = %d, want 0", n)
	}
}

// AC-AUT-03 and AC-AUT-13: every refused login waits for one of the turns to
// compute Argon2id, so an unknown email costs what a wrong password does.
func TestEveryLogInComputesArgon2id(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	for range maxHashing {
		in.module.hasher.slots <- struct{}{}
	}
	in.module.hasher.wait = 50 * time.Millisecond

	for name, c := range map[string]struct{ email, password string }{
		"wrong password":      {person, "a wrong password"},
		"unknown email":       {"unknown@example.com", password},
		"long password":       {person, strings.Repeat("a", maxPasswordLength+1)},
		"long, unknown email": {"unknown@example.com", strings.Repeat("a", maxPasswordLength+1)},
	} {
		got := in.logIn(t, c.email, c.password)
		if got.status != http.StatusServiceUnavailable {
			t.Errorf("%s with every turn taken = %d %s, want 503", name, got.status, got.body)
		}
	}

	hash, err := newHasher().hash(t.Context(), password)
	if err != nil {
		t.Fatal(err)
	}
	// Everything before the salt: algorithm, version and cost.
	cost := func(h string) string { return strings.Join(strings.Split(h, "$")[:4], "$") }
	if got := in.module.dummyHash; cost(got) != cost(hash) || len(got) != len(hash) {
		t.Errorf("dummy hash = %q, want the cost and size of %q", got, hash)
	}
}

func TestLogInRefusedRequests(t *testing.T) {
	in := newInstance(t, nil)
	field := func(name string, code problem.FieldErrorCode) problem.FieldError {
		return problem.FieldError{Field: name, Code: code}
	}
	for body, fields := range map[string][]problem.FieldError{
		`{}`: {field("email", problem.FieldErrorCodeRequired), field("password", problem.FieldErrorCodeRequired)},
		`{"email":"person@example.com","password":""}`: {field("password", problem.FieldErrorCodeRequired)},
		`{"email":"nobody","password":"x"}`:            {field("email", problem.FieldErrorCodeInvalidFormat)},
	} {
		wantProblem(t, in.send(t, http.MethodPost, loginPath, body),
			http.StatusUnprocessableEntity, problem.ProblemCodeValidationFailed, fields...)
	}
	for _, body := range []string{"", "null", "[]", "{", "email=a@example.com"} {
		wantProblem(t, in.send(t, http.MethodPost, loginPath, body), http.StatusBadRequest, problem.ProblemCodeInvalidRequest)
	}
}

// Every operation with a body takes application/json only, whatever its
// parameters, and the others need no type.
func TestContentType(t *testing.T) {
	in := newInstance(t, nil)
	body := `{"email":"person@example.com","password":"` + password + `","token":"x"}`
	for _, path := range []string{signUpPath, resendPath, verifyPathAPI, loginPath} {
		for _, contentType := range []string{
			"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data",
			"application/jsonp", "application/problem+json", "application/json; =", "text/plain;application/json",
		} {
			got := in.do(t, http.MethodPost, path, body, map[string]string{"Content-Type": contentType})
			wantProblem(t, got, http.StatusBadRequest, problem.ProblemCodeInvalidRequest)
		}
		for _, contentType := range []string{"application/json; charset=utf-8", "Application/JSON"} {
			got := in.do(t, http.MethodPost, path, body, map[string]string{"Content-Type": contentType})
			if got.status == http.StatusBadRequest {
				t.Errorf("%s with %q = %s", path, contentType, got.body)
			}
		}
	}
	// refresh and logout have no body.
	wantProblem(t, in.send(t, http.MethodPost, refreshPath, ""), http.StatusUnauthorized, problem.ProblemCodeSessionEnded)
	wantStatus(t, in.do(t, http.MethodPost, logoutPath, "", nil), http.StatusNoContent)
}

// AC-AUT-06: each refresh gives a new refresh token. The one before works for
// 10 s after it was first used, and no longer.
func TestRefreshRotatesTheToken(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	first := sessionOf(t, in.logIn(t, person, password))

	got := in.refresh(t, first.refresh)
	second := sessionOf(t, got)
	want := []string{
		"access_token=" + second.access.Value + accessAttributes,
		"refresh_token=" + second.refresh.Value + refreshAttributes,
	}
	if cookies := got.header.Values("Set-Cookie"); !slices.Equal(cookies, want) || got.body != "" {
		t.Errorf("Set-Cookie = %q and body %q, want %q", cookies, got.body, want)
	}
	if second.refresh.Value == first.refresh.Value {
		t.Error("the refresh token did not change")
	}

	// Another tab, with the first token, within the tolerance and at its end.
	// The tolerance counts from the first use, which the later ones keep.
	in.clock.Set(issued.Add(9 * time.Second))
	third := sessionOf(t, in.refresh(t, first.refresh))
	in.clock.Set(issued.Add(reuseTolerance))
	fourth := sessionOf(t, in.refresh(t, first.refresh))
	// Every one of them belongs to the session and works.
	for _, s := range []session{second, third, fourth} {
		sessionOf(t, in.refresh(t, s.refresh))
	}
	if n := in.count(t, "SELECT count(*) FROM sessions WHERE revoked_at IS NULL"); n != 1 {
		t.Errorf("live sessions = %d, want 1", n)
	}
}

// AC-AUT-07: a token presented again after the 10 s ends the session, its
// newest token included, and leaves the other sessions alone.
func TestLateReuseEndsTheSession(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	first := sessionOf(t, in.logIn(t, person, password))
	other := sessionOf(t, in.logIn(t, person, password))
	second := sessionOf(t, in.refresh(t, first.refresh))
	in.clock.Set(issued.Add(5 * time.Second))
	third := sessionOf(t, in.refresh(t, second.refresh))

	in.clock.Set(issued.Add(reuseTolerance + time.Microsecond))
	got := in.refresh(t, first.refresh)
	wantProblem(t, got, http.StatusUnauthorized, problem.ProblemCodeSessionEnded)
	if len(got.header.Values("Set-Cookie")) != 0 {
		t.Errorf("Set-Cookie = %q", got.header.Values("Set-Cookie"))
	}
	// Committed although the answer was 401.
	revoked := in.text(t, "SELECT revoked_at::text FROM sessions WHERE revoked_at IS NOT NULL")
	// The second is still within its own tolerance, and the third was never used.
	for name, s := range map[string]session{"second": second, "third": third, "first": first} {
		if got := in.refresh(t, s.refresh); got.status != http.StatusUnauthorized {
			t.Errorf("%s token of a revoked session = %d", name, got.status)
		}
	}
	if again := in.text(t, "SELECT revoked_at::text FROM sessions WHERE revoked_at IS NOT NULL"); again != revoked {
		t.Errorf("revoked_at changed from %s to %s", revoked, again)
	}
	sessionOf(t, in.refresh(t, other.refresh))
	if !strings.Contains(in.logs.String(), `"msg":"session revoked"`) {
		t.Error("the revocation is not logged")
	}
}

// AC-AUT-06 and AC-AUT-07: using a token within the tolerance does not start
// it again. It counts from the first use.
func TestToleranceCountsFromTheFirstUse(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	first := sessionOf(t, in.logIn(t, person, password))
	sessionOf(t, in.refresh(t, first.refresh))
	in.clock.Set(issued.Add(9 * time.Second))
	sessionOf(t, in.refresh(t, first.refresh))
	in.clock.Set(issued.Add(reuseTolerance + time.Microsecond))
	wantProblem(t, in.refresh(t, first.refresh), http.StatusUnauthorized, problem.ProblemCodeSessionEnded)
}

func TestRefreshWithoutASession(t *testing.T) {
	in := newInstance(t, nil)
	for name, got := range map[string]response{
		"no cookie":     in.do(t, http.MethodPost, refreshPath, "", nil),
		"empty token":   in.refresh(t, &http.Cookie{Name: refreshCookie}),
		"unknown token": in.refresh(t, &http.Cookie{Name: refreshCookie, Value: "unknown"}),
	} {
		t.Run(name, func(t *testing.T) {
			wantProblem(t, got, http.StatusUnauthorized, problem.ProblemCodeSessionEnded)
			if len(got.header.Values("Set-Cookie")) != 0 {
				t.Errorf("Set-Cookie = %q", got.header.Values("Set-Cookie"))
			}
		})
	}
}

const day = 24 * time.Hour

// AC-AUT-05: a session ends after 7 days without use.
func TestSessionEndsWithoutUse(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	unused := sessionOf(t, in.logIn(t, person, password))

	last := issued.Add(7*day - time.Microsecond)
	in.clock.Set(last)
	s = sessionOf(t, in.refresh(t, s.refresh))
	in.clock.Set(issued.Add(7 * day))
	wantProblem(t, in.refresh(t, unused.refresh), http.StatusUnauthorized, problem.ProblemCodeSessionEnded)

	// The use moved the limit.
	in.clock.Set(last.Add(7*day - time.Microsecond))
	s = sessionOf(t, in.refresh(t, s.refresh))
	in.clock.Set(last.Add(14*day - time.Microsecond))
	wantProblem(t, in.refresh(t, s.refresh), http.StatusUnauthorized, problem.ProblemCodeSessionEnded)
}

// AC-AUT-05: a session ends 30 days after login, however much it is used, and
// its refresh cookie does not outlive it.
func TestSessionEndsAfter30Days(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	refreshAt := func(after time.Duration, maxAge int) {
		t.Helper()
		in.clock.Set(issued.Add(after))
		s = sessionOf(t, in.refresh(t, s.refresh))
		if s.refresh.MaxAge != maxAge {
			t.Errorf("Max-Age of the refresh cookie after %s = %d, want %d", after, s.refresh.MaxAge, maxAge)
		}
	}
	const week = 7 * 24 * 3600
	refreshAt(6*day, week)
	refreshAt(12*day, week)
	refreshAt(18*day, week)
	refreshAt(23*day, week)
	refreshAt(24*day, 6*24*3600)
	refreshAt(30*day-90*time.Second, 90)
	// Rounded down.
	refreshAt(30*day-10*time.Second-500*time.Millisecond, 10)
	// Under a second left: the cookie expires at once, which Go reads as -1.
	refreshAt(30*day-500*time.Millisecond, -1)
	refreshAt(30*day-time.Microsecond, -1)
	in.clock.Set(issued.Add(30 * day))
	wantProblem(t, in.refresh(t, s.refresh), http.StatusUnauthorized, problem.ProblemCodeSessionEnded)
}

// AC-AUT-08: logout revokes the session and clears both cookies, and succeeds
// when there is none.
func TestLogOut(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	cleared := func(got response) {
		t.Helper()
		wantStatus(t, got, http.StatusNoContent)
		if cookies := got.header.Values("Set-Cookie"); !slices.Equal(cookies, clearedCookies) {
			t.Errorf("Set-Cookie = %q, want %q", cookies, clearedCookies)
		}
	}
	other := sessionOf(t, in.logIn(t, person, password))

	s := sessionOf(t, in.logIn(t, person, password))
	cleared(in.logOut(t, s.refresh))
	wantProblem(t, in.refresh(t, s.refresh), http.StatusUnauthorized, problem.ProblemCodeSessionEnded)
	cleared(in.logOut(t, s.refresh))

	// A used token, even a long time after its use, ends its session.
	first := sessionOf(t, in.logIn(t, person, password))
	second := sessionOf(t, in.refresh(t, first.refresh))
	in.clock.Set(issued.Add(time.Hour))
	cleared(in.logOut(t, first.refresh))
	wantProblem(t, in.refresh(t, second.refresh), http.StatusUnauthorized, problem.ProblemCodeSessionEnded)

	cleared(in.do(t, http.MethodPost, logoutPath, "", nil))
	cleared(in.logOut(t, &http.Cookie{Name: refreshCookie, Value: "unknown"}))
	if n := in.count(t, "SELECT count(*) FROM sessions WHERE revoked_at IS NULL"); n != 1 {
		t.Errorf("live sessions = %d, want the other one", n)
	}
	sessionOf(t, in.refresh(t, other.refresh))
}

// twoInstances are two modules on one database, as app-1 and app-2.
func twoInstances(t *testing.T) (a, b *instance) {
	t.Helper()
	db := testkit.Postgres(t)
	smtp := newSMTPServer(t, nil)
	a, b = newInstanceOn(t, db.DSN, smtp), newInstanceOn(t, db.DSN, smtp)
	a.pool, b.pool = db.Pool, db.Pool
	return a, b
}

// AC-AUT-14: a session made on one instance works on the other.
func TestSessionWorksOnEveryInstance(t *testing.T) {
	a, b := twoInstances(t)
	a.signedUp(t, person)
	s := sessionOf(t, a.logIn(t, person, password))
	wantStatus(t, b.account(t, s.access), http.StatusOK)
	s = sessionOf(t, b.refresh(t, s.refresh))
	wantStatus(t, a.account(t, s.access), http.StatusOK)
	wantStatus(t, a.logOut(t, s.refresh), http.StatusNoContent)
	wantProblem(t, b.refresh(t, s.refresh), http.StatusUnauthorized, problem.ProblemCodeSessionEnded)
}

// together runs the calls at the same time and returns their answers in order.
func together(calls ...func() response) []response {
	start := make(chan struct{})
	answers := make([]response, len(calls))
	var wg sync.WaitGroup
	for i, call := range calls {
		wg.Go(func() {
			<-start
			answers[i] = call()
		})
	}
	close(start)
	wg.Wait()
	return answers
}

// AC-AUT-06 and AC-AUT-14: many refreshes of one token at once, on both
// instances, all get a token of the session, and none revokes it. The clock of
// one instance is behind, so it sees a use in its future.
func TestConcurrentRefreshes(t *testing.T) {
	a, b := twoInstances(t)
	a.signedUp(t, person)
	s := sessionOf(t, a.logIn(t, person, password))
	b.clock.Set(issued.Add(-time.Second))

	const n = 40
	calls := make([]func() response, n)
	for i := range calls {
		in := []*instance{a, b}[i%2]
		calls[i] = func() response { return in.refresh(t, s.refresh) }
	}
	tokens := map[string]bool{}
	var next []session
	for _, got := range together(calls...) {
		made := sessionOf(t, got)
		tokens[made.refresh.Value] = true
		next = append(next, made)
	}
	if len(tokens) != n {
		t.Errorf("distinct tokens = %d, want %d", len(tokens), n)
	}
	for _, made := range next {
		sessionOf(t, a.refresh(t, made.refresh))
	}
	if got := a.count(t, "SELECT count(*) FROM sessions WHERE revoked_at IS NULL"); got != 1 {
		t.Errorf("live sessions = %d, want 1", got)
	}
}

// AC-AUT-07 and AC-AUT-08: a late reuse or a logout that races with refreshes
// of the newest token leaves no token of the session working.
func TestRevocationRacingWithRefreshes(t *testing.T) {
	a, b := twoInstances(t)
	a.signedUp(t, person)
	for name, revoke := range map[string]func(used, newest session) response{
		"late reuse": func(used, _ session) response { return b.refresh(t, used.refresh) },
		"logout":     func(_, newest session) response { return b.logOut(t, newest.refresh) },
	} {
		for range 10 {
			a.clock.Set(issued)
			b.clock.Set(issued)
			used := sessionOf(t, a.logIn(t, person, password))
			newest := sessionOf(t, a.refresh(t, used.refresh))
			a.clock.Set(issued.Add(time.Minute))
			b.clock.Set(issued.Add(time.Minute))

			calls := []func() response{func() response { return revoke(used, newest) }}
			for range 6 {
				calls = append(calls, func() response { return a.refresh(t, newest.refresh) })
			}
			for i, got := range together(calls...) {
				if got.status >= http.StatusInternalServerError {
					t.Errorf("%s: call %d = %d %s", name, i, got.status, got.body)
				}
				if i == 0 || got.status != http.StatusNoContent {
					continue
				}
				// Granted before the revocation, and dead after it.
				wantProblem(t, a.refresh(t, got.cookie(refreshCookie)),
					http.StatusUnauthorized, problem.ProblemCodeSessionEnded)
			}
			wantProblem(t, a.refresh(t, newest.refresh), http.StatusUnauthorized, problem.ProblemCodeSessionEnded)
		}
	}
}

// holdSessions locks every session, as a refresh in progress does, and returns
// what releases them.
func (in *instance) holdSessions(t *testing.T) (release func()) {
	t.Helper()
	tx, err := in.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) })
	if _, err := tx.Exec(t.Context(), "SELECT id FROM sessions FOR NO KEY UPDATE"); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// waitForLock waits until a statement of the database waits for a lock, or,
// with false, until none does.
func (in *instance) waitForLock(t *testing.T, want bool) {
	t.Helper()
	const waiting = "SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()"
	for deadline := time.Now().Add(waitLimit); (in.count(t, waiting) > 0) != want; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("a statement waiting for a lock: want %v", want)
		}
	}
}

// leaveWhileWaiting calls handler with token while the session is held, takes
// the client away, releases the session and returns what the handler answered.
func (in *instance) leaveWhileWaiting(t *testing.T, handler http.HandlerFunc, token *http.Cookie) int {
	t.Helper()
	release := in.holdSessions(t)
	gone, leave := context.WithCancel(t.Context())
	defer leave()
	req := newRequest(t, http.MethodPost, "/", "").WithContext(gone)
	req.AddCookie(&http.Cookie{Name: token.Name, Value: token.Value})

	var code int
	done := make(chan struct{})
	go func() {
		defer close(done)
		code = record(handler, req).Code
	}()
	in.waitForLock(t, true)
	leave()
	// Time for a handler that gives up with its client to do so. PostgreSQL
	// hears of it a little later, and until then would still run the statement
	// once the session is released.
	select {
	case <-done:
		in.waitForLock(t, false)
	case <-time.After(200 * time.Millisecond):
	}
	release()
	<-done
	return code
}

const revokedSessions = "SELECT count(*) FROM sessions WHERE revoked_at IS NOT NULL"

// AC-AUT-07: a late reuse ends the session even if its client leaves before the
// revocation is committed.
func TestLateReuseIsNotLostWithItsClient(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	first := sessionOf(t, in.logIn(t, person, password))
	sessionOf(t, in.refresh(t, first.refresh))
	in.clock.Set(issued.Add(time.Minute))

	in.leaveWhileWaiting(t, in.module.RefreshSession, first.refresh)

	if n := in.count(t, revokedSessions); n != 1 {
		t.Errorf("revoked sessions = %d, want 1", n)
	}
}

// AC-AUT-08: a logout revokes the session even if its client leaves, as when the
// tab is closed at once.
func TestLogOutIsNotLostWithItsClient(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))

	in.leaveWhileWaiting(t, in.module.LogOut, s.refresh)

	if n := in.count(t, revokedSessions); n != 1 {
		t.Errorf("revoked sessions = %d, want 1", n)
	}
}

// AC-AUT-07: a rotation whose client left is not committed. It would use up the
// token, and presenting it again later would end the session.
func TestRotationIsRolledBackWithoutItsClient(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))

	if code := in.leaveWhileWaiting(t, in.module.RefreshSession, s.refresh); code != statusClientClosedRequest {
		t.Errorf("status = %d, want %d", code, statusClientClosedRequest)
	}

	if n := in.count(t, "SELECT count(*) FROM refresh_tokens WHERE used_at IS NULL"); n != 1 {
		t.Errorf("unused tokens = %d, want 1", n)
	}
	if n := in.count(t, "SELECT count(*) FROM refresh_tokens"); n != 1 {
		t.Errorf("tokens = %d, want 1", n)
	}
	in.clock.Set(issued.Add(time.Minute))
	sessionOf(t, in.refresh(t, s.refresh))
}

// AC-AUT-06: the 10 s are counted to when the request arrived, so waiting for
// the session does not count against them.
func TestWaitingForTheSessionIsNotReuse(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	first := sessionOf(t, in.logIn(t, person, password))
	sessionOf(t, in.refresh(t, first.refresh))

	release := in.holdSessions(t)
	in.clock.Set(issued.Add(5 * time.Second))
	answer := make(chan response, 1)
	go func() { answer <- in.refresh(t, first.refresh) }()
	in.waitForLock(t, true)
	in.clock.Set(issued.Add(20 * time.Second))
	release()

	sessionOf(t, <-answer)
}

// AC-AUT-05: an instance whose clock is behind does not move the last use back,
// which would end the session early.
func TestLastUseNeverGoesBack(t *testing.T) {
	a, b := twoInstances(t)
	a.signedUp(t, person)
	s := sessionOf(t, a.logIn(t, person, password))
	b.clock.Set(issued.Add(-time.Hour))

	sessionOf(t, b.refresh(t, s.refresh))

	if n := a.count(t, "SELECT count(*) FROM sessions WHERE last_used_at = $1", issued); n != 1 {
		t.Errorf("sessions last used at login = %d, want 1", n)
	}
}

// A refresh waits for whoever holds its session, and sees what they did.
func TestRefreshSeesARevocationInProgress(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))

	tx, err := in.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), "UPDATE sessions SET revoked_at = $1", issued); err != nil {
		t.Fatal(err)
	}

	answer := make(chan response, 1)
	go func() { answer <- in.refresh(t, s.refresh) }()
	for deadline := time.Now().Add(waitLimit); ; time.Sleep(5 * time.Millisecond) {
		if in.count(t, "SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()") > 0 {
			break
		}
		select {
		case got := <-answer:
			t.Fatalf("the refresh did not wait: %d %s", got.status, got.body)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the refresh neither waited nor answered")
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantProblem(t, <-answer, http.StatusUnauthorized, problem.ProblemCodeSessionEnded)
	if n := in.count(t, "SELECT count(*) FROM refresh_tokens"); n != 1 {
		t.Errorf("tokens = %d, want 1", n)
	}
}

// AC-AUT-15: an authenticated user reads their email and whether it is
// verified, as the database says.
func TestAccount(t *testing.T) {
	in := newInstance(t, nil)
	token := in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))

	read := func(want string) {
		t.Helper()
		got := in.account(t, s.access)
		wantStatus(t, got, http.StatusOK)
		if ct := got.header.Get("Content-Type"); ct != "application/json" || got.body != want+"\n" {
			t.Errorf("account = %s %q, want %s", ct, got.body, want)
		}
	}
	read(`{"firstName":"Grimhilde","lastName":"Oddvarsson","email":"person@example.com","emailVerified":false}`)
	wantStatus(t, in.verify(t, token), http.StatusNoContent)
	// The same access token.
	read(`{"firstName":"Grimhilde","lastName":"Oddvarsson","email":"person@example.com","emailVerified":true}`)
}

// The Go API for the other modules: the account of the request, and whether its
// email is verified.
func TestRequireAccount(t *testing.T) {
	in := newInstance(t, nil)
	token := in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	id := in.text(t, "SELECT id::text FROM users")

	var seen pgtype.UUID
	handler := in.module.RequireAccount(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ok bool
		if seen, ok = AccountID(r.Context()); !ok {
			t.Error("no account in the context")
		}
		w.WriteHeader(http.StatusTeapot)
	}))
	serve := func(c *http.Cookie) int {
		req := newRequest(t, http.MethodGet, "/", "")
		if c != nil {
			req.AddCookie(c)
		}
		return record(handler, req).Code
	}
	if code := serve(s.access); code != http.StatusTeapot || seen.String() != id {
		t.Errorf("= %d, account %s, want %s", code, seen.String(), id)
	}
	if code := serve(nil); code != http.StatusUnauthorized {
		t.Errorf("without a cookie = %d, want 401", code)
	}
	if _, ok := AccountID(t.Context()); ok {
		t.Error("an account without authentication")
	}

	verified := func(account pgtype.UUID, want bool) {
		t.Helper()
		if got, err := in.module.EmailVerified(t.Context(), account); got != want || err != nil {
			t.Errorf("EmailVerified = %v, %v, want %v", got, err, want)
		}
	}
	verified(seen, false)
	wantStatus(t, in.verify(t, token), http.StatusNoContent)
	verified(seen, true)
	verified(pgtype.UUID{Valid: true}, false)
}
