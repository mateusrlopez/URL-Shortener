package identity

import (
	"context"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

const (
	recoveryPath = "/api/v1/auth/password-recovery"
	resetPathAPI = "/api/v1/auth/password-reset"
	passwordPath = "/api/v1/account/password"

	// newPassword is recognizable wherever it leaks.
	newPassword   = "Hd4 recognizable replacement 2Lm"
	otherPassword = "Bn6 recognizable alternative 5Rt"
)

var resetPattern = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(appURL) + `/reset-password#token=([A-Za-z0-9_-]+)$`)

func (in *instance) requestRecovery(t testing.TB, email string) response {
	t.Helper()
	return in.send(t, http.MethodPost, recoveryPath, jsonBody(t, map[string]any{"email": email}))
}

// recoveryToken asks for a link and returns the token of the email.
func (in *instance) recoveryToken(t testing.TB, email string) string {
	t.Helper()
	wantStatus(t, in.requestRecovery(t, email), http.StatusAccepted)
	msg := in.smtp.next(t)
	found := resetPattern.FindStringSubmatch(msg.data)
	if msg.to != email || found == nil {
		t.Fatalf("email to %q, want a recovery link to %q: %q", msg.to, email, msg.data)
	}
	return found[1]
}

func (in *instance) reset(t testing.TB, token, password string) response {
	t.Helper()
	return in.send(t, http.MethodPost, resetPathAPI,
		jsonBody(t, map[string]any{"token": token, "password": password}))
}

func (in *instance) change(t testing.TB, access *http.Cookie, current, next string) response {
	t.Helper()
	return in.do(t, http.MethodPut, passwordPath,
		jsonBody(t, map[string]any{"currentPassword": current, "newPassword": next}),
		map[string]string{"Content-Type": "application/json"}, access)
}

// wantCleared checks that a response expires both cookies, with the path and
// the attributes they are set with (AC-AUT-11).
func wantCleared(t testing.TB, got response) {
	t.Helper()
	wantStatus(t, got, http.StatusNoContent)
	const attributes = "; Max-Age=0; HttpOnly; Secure; SameSite=Lax"
	want := []string{
		"access_token=; Path=/api/v1" + attributes,
		"refresh_token=; Path=/api/v1/auth" + attributes,
	}
	if cookies := got.header.Values("Set-Cookie"); !slices.Equal(cookies, want) {
		t.Errorf("Set-Cookie = %q, want %q", cookies, want)
	}
}

func wantNoCookies(t testing.TB, got response) {
	t.Helper()
	if cookies := got.header.Values("Set-Cookie"); len(cookies) != 0 {
		t.Errorf("Set-Cookie = %q, want none", cookies)
	}
}

func wantSessionEnded(t testing.TB, got response) {
	t.Helper()
	wantProblem(t, got, http.StatusUnauthorized, problem.ProblemCodeSessionEnded)
}

func wantInvalidToken(t testing.TB, got response) {
	t.Helper()
	wantProblem(t, got, http.StatusUnprocessableEntity, problem.ProblemCodeInvalidToken)
	wantNoCookies(t, got)
}

func wantIncorrect(t testing.TB, got response) {
	t.Helper()
	wantProblem(t, got, http.StatusUnprocessableEntity, problem.ProblemCodeCurrentPasswordIncorrect)
	wantNoCookies(t, got)
}

const (
	passwordHashes = "SELECT string_agg(password_hash, ',') FROM users"
	liveSessions   = "SELECT count(*) FROM sessions WHERE revoked_at IS NULL"
	verifiedAt     = "SELECT coalesce(verified_at::text, 'no') FROM users"
)

// AC-AUT-09 and AC-AUT-13: the link works until 30 minutes after it was
// created, not at exactly that, and only its hash is stored. It is created by
// one instance and used on the other. An unverified account gets one.
func TestRecoveryLinkExpiresAfter30Minutes(t *testing.T) {
	a, b := twoInstances(t)
	a.signedUp(t, person)
	token := a.recoveryToken(t, person)
	if n := a.count(t, "SELECT count(*) FROM email_tokens WHERE purpose = 'password_recovery' AND hash = $1 AND expires_at = $2",
		hashToken(token), issued.Add(30*time.Minute)); n != 1 {
		t.Errorf("tokens stored by their hash, expiring 30 minutes later = %d, want 1", n)
	}

	for name, at := range map[string]time.Duration{"at 30 minutes": 30 * time.Minute, "after": 30*time.Minute + time.Second} {
		b.clock.Set(issued.Add(at))
		if got := b.reset(t, token, newPassword); got.status != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s", name, got.status, got.body)
		}
	}
	b.clock.Set(issued.Add(30*time.Minute - time.Microsecond))
	wantCleared(t, b.reset(t, token, newPassword))
	sessionOf(t, a.logIn(t, person, newPassword))
}

// AC-AUT-03: each response of sign-up, resend, login and recovery is the same
// for an unknown, an unverified and a verified email, and recovery sends
// nothing to an address without an account.
func TestNoResponseTellsWhetherAnEmailHasAnAccount(t *testing.T) {
	in := newInstance(t, nil)
	const unverified, verified, unknown = "unverified@example.com", "verified@example.com", "unknown@example.com"
	in.signedUp(t, unverified)
	wantStatus(t, in.verify(t, in.signedUp(t, verified)), http.StatusNoContent)

	same := func(operation string, status int, call func(email string) response, emails ...string) {
		t.Helper()
		first := call(emails[0])
		wantStatus(t, first, status)
		wantNoCookies(t, first)
		for _, email := range emails[1:] {
			if got := call(email); visible(got) != visible(first) {
				t.Errorf("%s of %s:\n%s\nwant\n%s", operation, email, visible(got), visible(first))
			}
		}
	}
	same("recovery", http.StatusAccepted, func(email string) response { return in.requestRecovery(t, email) },
		unknown, unverified, verified)
	for range 2 {
		msg := in.smtp.next(t)
		if (msg.to != unverified && msg.to != verified) || !resetPattern.MatchString(msg.data) {
			t.Errorf("email to %s: %q, want a recovery link to an account", msg.to, msg.data)
		}
	}
	same("login", http.StatusUnauthorized, func(email string) response { return in.logIn(t, email, "a wrong password") },
		unknown, unverified, verified)
	same("resend", http.StatusAccepted, func(email string) response { return in.resend(t, email) },
		unknown, unverified, verified)
	in.smtp.nextToken(t, unverified)
	same("sign-up", http.StatusAccepted, func(email string) response { return in.signUp(t, email, password) },
		"new@example.com", unverified, verified)
	for range 3 {
		if msg := in.smtp.next(t); msg.to == unknown {
			t.Errorf("email to %s", msg.to)
		}
	}
	in.noMoreEmail(t)
}

func TestRecoveryRequestRefused(t *testing.T) {
	in := newInstance(t, nil)
	wantProblem(t, in.send(t, http.MethodPost, recoveryPath, `{}`), http.StatusUnprocessableEntity,
		problem.ProblemCodeValidationFailed,
		problem.FieldError{Field: "email", Code: problem.FieldErrorCodeRequired})
	wantProblem(t, in.requestRecovery(t, "not an address"), http.StatusUnprocessableEntity,
		problem.ProblemCodeValidationFailed,
		problem.FieldError{Field: "email", Code: problem.FieldErrorCodeInvalidFormat})
	in.noMoreEmail(t)
}

// AC-AUT-09: a link works once, a new one cancels the earlier, and no token of
// another kind works. An invalid password consumes nothing.
func TestInvalidRecoveryTokens(t *testing.T) {
	in := newInstance(t, nil)
	verification := in.signedUp(t, person)
	canceled := in.recoveryToken(t, person)
	token := in.recoveryToken(t, person)
	hashes := in.text(t, passwordHashes)

	for name, bad := range map[string]string{
		"unknown":      strings.Repeat("A", 43),
		"empty":        "",
		"malformed":    "not a token",
		"very long":    strings.Repeat("a", 10_000),
		"canceled":     canceled,
		"verification": verification,
		"its hash":     hex.EncodeToString(hashToken(token)),
	} {
		t.Run(name, func(t *testing.T) { wantInvalidToken(t, in.reset(t, bad, newPassword)) })
	}

	field := func(code problem.FieldErrorCode) problem.FieldError {
		return problem.FieldError{Field: "password", Code: code}
	}
	for password, code := range map[string]problem.FieldErrorCode{
		"":                       problem.FieldErrorCodeRequired,
		strings.Repeat("a", 11):  problem.FieldErrorCodeTooShort,
		strings.Repeat("é", 129): problem.FieldErrorCodeTooLong,
	} {
		wantProblem(t, in.reset(t, token, password), http.StatusUnprocessableEntity,
			problem.ProblemCodeValidationFailed, field(code))
	}
	for _, body := range []string{`{"password":"` + newPassword + `"}`, `{"token":null}`, `{"token":1}`, `[]`} {
		wantProblem(t, in.send(t, http.MethodPost, resetPathAPI, body),
			http.StatusBadRequest, problem.ProblemCodeInvalidRequest)
	}
	if got := in.text(t, passwordHashes); got != hashes {
		t.Error("a refused reset changed the password")
	}
	if got := in.text(t, verifiedAt); got != "no" {
		t.Errorf("verified_at after refused resets = %s", got)
	}

	// 128 characters, counted as characters and not bytes.
	longest := strings.Repeat("é", maxPasswordLength)
	wantCleared(t, in.reset(t, token, longest))
	wantInvalidToken(t, in.reset(t, token, newPassword))
	sessionOf(t, in.logIn(t, person, longest))
}

// A token that does not work costs no Argon2id computation: with every turn
// taken, it is still answered.
func TestNoComputationForATokenThatDoesNotWork(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	token := in.recoveryToken(t, person)
	for range maxHashing {
		in.module.hasher.slots <- struct{}{}
	}
	in.module.hasher.wait = 50 * time.Millisecond

	wantInvalidToken(t, in.reset(t, "unknown", newPassword))
	wantStatus(t, in.reset(t, token, newPassword), http.StatusServiceUnavailable)
	in.clock.Set(issued.Add(time.Hour))
	wantInvalidToken(t, in.reset(t, token, newPassword))
}

// AC-AUT-09: whether the token works is decided when it is consumed, so one
// that expires while the new password is hashed does not set it.
func TestRecoveryLinkThatExpiresDuringTheReset(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	link := in.recoveryToken(t, person)
	hashes := in.text(t, passwordHashes)
	// The first reading of the clock finds the token good, the later ones do not.
	var readings atomic.Int32
	in.module.now = func() time.Time {
		if readings.Add(1) == 1 {
			return issued
		}
		return issued.Add(recoveryTTL)
	}

	wantInvalidToken(t, in.reset(t, link, newPassword))

	if got := in.text(t, passwordHashes); got != hashes {
		t.Error("the password changed")
	}
}

// sessionsOn logs in on both instances and refreshes one of the sessions.
func sessionsOn(t *testing.T, a, b *instance) []session {
	t.Helper()
	first := sessionOf(t, a.logIn(t, person, password))
	return []session{
		sessionOf(t, a.refresh(t, first.refresh)),
		sessionOf(t, b.logIn(t, person, password)),
		sessionOf(t, b.logIn(t, person, password)),
	}
}

// wantAllRevoked checks that no refresh token of sessions works on either
// instance, that the old password does not and the new one does.
func wantAllRevoked(t *testing.T, a, b *instance, sessions []session) {
	t.Helper()
	for _, s := range sessions {
		wantSessionEnded(t, a.refresh(t, s.refresh))
		wantSessionEnded(t, b.refresh(t, s.refresh))
		// An access token already issued works until it expires (AC-AUT-11).
		wantStatus(t, b.account(t, s.access), http.StatusOK)
	}
	if n := a.count(t, liveSessions+
		" AND user_id = (SELECT id FROM users WHERE email = 'person@example.com')"); n != 0 {
		t.Errorf("live sessions = %d, want 0", n)
	}
	wantStatus(t, b.logIn(t, person, password), http.StatusUnauthorized)
	sessionOf(t, b.logIn(t, person, newPassword))
}

// otherAccount signs up someone else with a session, which nothing done to
// person may end.
func otherAccount(t *testing.T, in *instance) session {
	t.Helper()
	in.signedUp(t, "other@example.com")
	return sessionOf(t, in.logIn(t, "other@example.com", password))
}

// AC-AUT-09 and AC-AUT-11: a reset revokes every session of the account on
// every instance, clears the cookies and verifies the email. A verification
// link still unused answers 204 afterwards and changes nothing.
func TestResetRevokesEverySessionAndVerifiesTheEmail(t *testing.T) {
	a, b := twoInstances(t)
	verification := a.signedUp(t, person)
	sessions := sessionsOn(t, a, b)
	bystander := otherAccount(t, a)
	token := a.recoveryToken(t, person)
	const ofPerson = verifiedAt + " WHERE email = 'person@example.com'"
	if got := a.text(t, ofPerson); got != "no" {
		t.Fatalf("verified_at after asking for a link = %s", got)
	}

	b.clock.Set(issued.Add(time.Minute))
	got := b.send(t, http.MethodPost, resetPathAPI,
		jsonBody(t, map[string]any{"token": token, "password": newPassword}))
	wantCleared(t, got)

	// Before wantAllRevoked, which logs in with the new password.
	sessionOf(t, a.refresh(t, bystander.refresh))
	if body := a.account(t, sessions[0].access).body; !strings.Contains(body, `"emailVerified":true`) {
		t.Errorf("account after the reset = %s", body)
	}
	first := a.text(t, ofPerson)
	if a.count(t, "SELECT count(*) FROM users WHERE verified_at = $1", issued.Add(time.Minute)) != 1 {
		t.Errorf("verified_at = %s, want the time of the reset, of one account", first)
	}
	a.clock.Set(issued.Add(2 * time.Minute))
	wantStatus(t, a.verify(t, verification), http.StatusNoContent)
	if now := a.text(t, ofPerson); now != first {
		t.Errorf("verified_at after the old verification link = %s, want %s", now, first)
	}
	wantStatus(t, a.verify(t, verification), http.StatusUnprocessableEntity)

	a.clock.Set(issued)
	b.clock.Set(issued)
	wantAllRevoked(t, a, b, sessions)
}

// AC-AUT-09: a reset keeps the time of the first verification.
func TestResetKeepsTheFirstVerification(t *testing.T) {
	in := newInstance(t, nil)
	wantStatus(t, in.verify(t, in.signedUp(t, person)), http.StatusNoContent)
	first := in.text(t, verifiedAt)
	token := in.recoveryToken(t, person)
	in.clock.Set(issued.Add(time.Minute))
	wantCleared(t, in.reset(t, token, newPassword))
	if got := in.text(t, verifiedAt); got != first {
		t.Errorf("verified_at = %s, want %s", got, first)
	}
}

// AC-AUT-09, AC-AUT-10 and AC-AUT-11: a change revokes every session on every instance,
// the one of the request included, clears the cookies and verifies nothing. A
// link sent before it does not set the password again.
func TestChangeRevokesEverySession(t *testing.T) {
	a, b := twoInstances(t)
	verification := a.signedUp(t, person)
	sessions := sessionsOn(t, a, b)
	link := a.recoveryToken(t, person)

	wantCleared(t, b.change(t, sessions[0].access, password, newPassword))

	if got := a.text(t, verifiedAt); got != "no" {
		t.Errorf("verified_at after a change = %s", got)
	}
	wantInvalidToken(t, a.reset(t, link, otherPassword))
	if n := a.count(t, "SELECT count(*) FROM email_tokens WHERE purpose = 'password_recovery' AND used_at IS NOT NULL"); n != 1 {
		t.Errorf("canceled links kept = %d, want 1", n)
	}
	wantAllRevoked(t, a, b, sessions)
	// The verification link is left alone.
	wantStatus(t, a.verify(t, verification), http.StatusNoContent)
	// A link asked for afterwards works.
	wantCleared(t, a.reset(t, a.recoveryToken(t, person), otherPassword))
}

// AC-AUT-10: without the current password nothing changes, and only a request
// with an access token is looked at.
func TestChangeRefused(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	link := in.recoveryToken(t, person)
	hashes := in.text(t, passwordHashes)

	wantIncorrect(t, in.change(t, s.access, "a wrong password", newPassword))
	wantIncorrect(t, in.change(t, s.access, "x", newPassword))
	wantIncorrect(t, in.change(t, s.access, strings.Repeat("a", maxPasswordLength+1), newPassword))
	wantIncorrect(t, in.change(t, s.access, password+strings.Repeat("a", maxPasswordLength), newPassword))

	validation := func(current, next string, fields ...problem.FieldError) {
		t.Helper()
		got := in.change(t, s.access, current, next)
		wantProblem(t, got, http.StatusUnprocessableEntity, problem.ProblemCodeValidationFailed, fields...)
		wantNoCookies(t, got)
	}
	required := problem.FieldErrorCodeRequired
	validation("", "", problem.FieldError{Field: "currentPassword", Code: required},
		problem.FieldError{Field: "newPassword", Code: required})
	validation(password, "short", problem.FieldError{Field: "newPassword", Code: problem.FieldErrorCodeTooShort})
	validation(password, strings.Repeat("a", 129),
		problem.FieldError{Field: "newPassword", Code: problem.FieldErrorCodeTooLong})
	// Both wrong: the fields come first, and the two codes never together.
	validation("a wrong password", "short",
		problem.FieldError{Field: "newPassword", Code: problem.FieldErrorCodeTooShort})

	header := map[string]string{"Content-Type": "application/json"}
	for _, body := range []string{`{`, `null`, `{"currentPassword":1,"newPassword":"x"}`} {
		wantProblem(t, in.do(t, http.MethodPut, passwordPath, body, header, s.access),
			http.StatusBadRequest, problem.ProblemCodeInvalidRequest)
	}
	wantProblem(t, in.do(t, http.MethodPut, passwordPath, `{}`, nil, s.access),
		http.StatusBadRequest, problem.ProblemCodeInvalidRequest)
	// Authentication comes before the body.
	for _, cookie := range []*http.Cookie{
		{Name: accessCookie},
		{Name: accessCookie, Value: s.access.Value + "x"},
		{Name: refreshCookie, Value: s.refresh.Value},
	} {
		wantProblem(t, in.do(t, http.MethodPut, passwordPath, `{`, header, cookie),
			http.StatusUnauthorized, problem.ProblemCodeUnauthenticated)
	}
	other := map[string]string{"Content-Type": "application/json", "Origin": "http://evil.example"}
	for method, path := range map[string]string{http.MethodPut: passwordPath, http.MethodPost: resetPathAPI} {
		wantProblem(t, in.do(t, method, path, `{}`, other, s.access),
			http.StatusForbidden, problem.ProblemCodeOriginNotAllowed)
	}
	wantProblem(t, in.do(t, http.MethodPost, recoveryPath, `{}`, other),
		http.StatusForbidden, problem.ProblemCodeOriginNotAllowed)
	in.clock.Set(issued.Add(accessTTL))
	wantProblem(t, in.change(t, s.access, password, newPassword),
		http.StatusUnauthorized, problem.ProblemCodeUnauthenticated)
	in.clock.Set(issued)

	if got := in.text(t, passwordHashes); got != hashes {
		t.Error("a refused change changed the password")
	}
	sessionOf(t, in.refresh(t, s.refresh))
	wantCleared(t, in.reset(t, link, newPassword))
}

// The access token of a session that was revoked still works for up to 15
// minutes, so it can change the password, with the current one only.
func TestChangeWithTheTokenOfARevokedSession(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	live := sessionOf(t, in.logIn(t, person, password))
	wantStatus(t, in.logOut(t, s.refresh), http.StatusNoContent)

	wantIncorrect(t, in.change(t, s.access, "a wrong password", newPassword))
	wantCleared(t, in.change(t, s.access, password, newPassword))
	wantSessionEnded(t, in.refresh(t, live.refresh))
	wantIncorrect(t, in.change(t, s.access, password, otherPassword))
}

// A change computes Argon2id twice and takes one turn at a time, so that it
// works when there is only one.
func TestChangeNeedsOneTurnAtATime(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	for range maxHashing - 1 {
		in.module.hasher.slots <- struct{}{}
	}
	wantCleared(t, in.change(t, s.access, password, newPassword))
}

// AC-AUT-10: a current password over 128 characters is answered without taking
// a turn to compute Argon2id: with every turn taken, it is still answered.
func TestNoComputationForACurrentPasswordThatIsTooLong(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	for range maxHashing {
		in.module.hasher.slots <- struct{}{}
	}
	in.module.hasher.wait = 50 * time.Millisecond

	wantIncorrect(t, in.change(t, s.access, strings.Repeat("a", maxPasswordLength+1), newPassword))
	// One of the longest length there can be does take a turn.
	got := in.change(t, s.access, strings.Repeat("a", maxPasswordLength), newPassword)
	wantStatus(t, got, http.StatusServiceUnavailable)
}

// AC-AUT-11: a change revokes the sessions that are not revoked yet, and keeps
// the time at which another one was.
func TestChangeKeepsTheTimeOfAnEarlierRevocation(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	ended := sessionOf(t, in.logIn(t, person, password))
	live := sessionOf(t, in.logIn(t, person, password))
	wantStatus(t, in.logOut(t, ended.refresh), http.StatusNoContent)

	in.clock.Set(issued.Add(time.Minute))
	wantCleared(t, in.change(t, live.access, password, newPassword))

	const revokedAt = "SELECT count(*) FROM sessions WHERE revoked_at = $1"
	if n := in.count(t, revokedAt, issued); n != 1 {
		t.Errorf("sessions revoked at the logout = %d, want 1", n)
	}
	if n := in.count(t, revokedAt, issued.Add(time.Minute)); n != 1 {
		t.Errorf("sessions revoked at the change = %d, want 1", n)
	}
}

// wantUnchanged checks that a change or a reset that failed left everything as
// it was.
func wantUnchanged(t *testing.T, in *instance, hashes string, s session, link string) {
	t.Helper()
	if got := in.text(t, passwordHashes); got != hashes {
		t.Error("the password changed")
	}
	if got := in.text(t, verifiedAt); got != "no" {
		t.Errorf("verified_at = %s", got)
	}
	if n := in.count(t, liveSessions); n != 1 {
		t.Errorf("live sessions = %d, want 1", n)
	}
	if n := in.count(t, "SELECT count(*) FROM email_tokens WHERE purpose = 'password_recovery' AND used_at IS NULL AND hash = $1",
		hashToken(link)); n != 1 {
		t.Error("the link was consumed or canceled")
	}
}

func (in *instance) exec(t testing.TB, query string) {
	t.Helper()
	if _, err := in.pool.Exec(t.Context(), query); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

const breakFunction = `CREATE FUNCTION break() RETURNS trigger LANGUAGE plpgsql
	AS $$ BEGIN RAISE EXCEPTION 'broken on purpose'; END $$`

// AC-AUT-09 and AC-AUT-11: a failure at any step of the transaction leaves the password, the
// sessions, the verification and the link as they were.
func TestFailureInTheMiddleChangesNothing(t *testing.T) {
	for name, trigger := range map[string]string{
		"revoking": "CREATE TRIGGER break BEFORE UPDATE ON sessions FOR EACH ROW EXECUTE FUNCTION break()",
		"the link": "CREATE TRIGGER break BEFORE UPDATE ON email_tokens FOR EACH ROW EXECUTE FUNCTION break()",
		"commit": "CREATE CONSTRAINT TRIGGER break AFTER UPDATE ON sessions DEFERRABLE INITIALLY DEFERRED " +
			"FOR EACH ROW EXECUTE FUNCTION break()",
	} {
		t.Run(name, func(t *testing.T) {
			in := newInstance(t, nil)
			in.signedUp(t, person)
			s := sessionOf(t, in.logIn(t, person, password))
			link := in.recoveryToken(t, person)
			hashes := in.text(t, passwordHashes)
			in.exec(t, breakFunction)
			in.exec(t, trigger)

			for flow, got := range map[string]response{
				"change": in.change(t, s.access, password, newPassword),
				"reset":  in.reset(t, link, newPassword),
			} {
				t.Run(flow, func(t *testing.T) {
					wantProblem(t, got, http.StatusInternalServerError, problem.ProblemCodeInternalError)
					wantNoCookies(t, got)
					wantUnchanged(t, in, hashes, s, link)
				})
			}
			noSecrets(t, in.logs.String(), newPassword, link, s.access.Value, s.refresh.Value, "$argon2id")
		})
	}
}

// flows are the calls of change and reset made straight to their handlers, so
// that a test can take the client away.
func (in *instance) flows(t *testing.T, s session, link string) map[string]func(context.Context) int {
	t.Helper()
	call := func(handler http.HandlerFunc, method string, body map[string]any) func(context.Context) int {
		content := jsonBody(t, body)
		return func(ctx context.Context) int {
			req := httptest.NewRequestWithContext(ctx, method, "/", strings.NewReader(content))
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(&http.Cookie{Name: accessCookie, Value: s.access.Value})
			return record(handler, req).Code
		}
	}
	return map[string]func(context.Context) int{
		"change": call(in.module.ChangePassword, http.MethodPut,
			map[string]any{"currentPassword": password, "newPassword": newPassword}),
		"reset": call(in.module.ResetPassword, http.MethodPost,
			map[string]any{"token": link, "password": newPassword}),
	}
}

// leaveDuringTheRevocation runs call, takes the client away while it waits to
// revoke a session, then lets it go on.
func (in *instance) leaveDuringTheRevocation(t *testing.T, call func(context.Context) int) int {
	t.Helper()
	release := in.holdSessions(t)
	gone, leave := context.WithCancel(t.Context())
	defer leave()
	var code int
	done := make(chan struct{})
	go func() {
		defer close(done)
		code = call(gone)
	}()
	in.waitForLock(t, true)
	leave()
	// Time for a handler that gives up with its client to do so.
	select {
	case <-done:
		in.waitForLock(t, false)
	case <-time.After(200 * time.Millisecond):
	}
	release()
	<-done
	return code
}

// AC-AUT-11: once decided, a change is committed even if its client leaves.
func TestChangeIsNotLostWithItsClient(t *testing.T) {
	for _, flow := range []string{"change", "reset"} {
		t.Run(flow, func(t *testing.T) {
			in := newInstance(t, nil)
			in.signedUp(t, person)
			s := sessionOf(t, in.logIn(t, person, password))
			link := in.recoveryToken(t, person)

			in.leaveDuringTheRevocation(t, in.flows(t, s, link)[flow])

			if n := in.count(t, liveSessions); n != 0 {
				t.Errorf("live sessions = %d, want 0", n)
			}
			sessionOf(t, in.logIn(t, person, newPassword))
		})
	}
}

// A client that leaves before the change is decided changes nothing, and is not
// an error of the server.
func TestClientThatLeavesBeforeTheChange(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	link := in.recoveryToken(t, person)
	hashes := in.text(t, passwordHashes)
	for range maxHashing {
		in.module.hasher.slots <- struct{}{}
	}
	gone, leave := context.WithCancel(t.Context())
	leave()

	calls := in.flows(t, s, link)
	calls["recovery"] = func(ctx context.Context) int {
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", strings.NewReader(`{"email":"person@example.com"}`))
		req.Header.Set("Content-Type", "application/json")
		return record(http.HandlerFunc(in.module.RequestPasswordRecovery), req).Code
	}
	for name, call := range calls {
		if code := call(gone); code != statusClientClosedRequest {
			t.Errorf("%s = %d, want %d", name, code, statusClientClosedRequest)
		}
	}
	wantUnchanged(t, in, hashes, s, link)
	if logs := in.logs.String(); strings.Contains(logs, `"level":"ERROR"`) {
		t.Errorf("logged as an error: %s", logs)
	}
}

// A revocation that fails after its client left is answered to no one, so the
// log has the cause.
func TestRevocationThatFailsWithoutItsClientIsLogged(t *testing.T) {
	for _, flow := range []string{"change", "reset", "logout"} {
		t.Run(flow, func(t *testing.T) {
			in := newInstance(t, nil)
			in.signedUp(t, person)
			s := sessionOf(t, in.logIn(t, person, password))
			link := in.recoveryToken(t, person)
			calls := in.flows(t, s, link)
			calls["logout"] = func(ctx context.Context) int {
				req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", nil)
				req.AddCookie(&http.Cookie{Name: refreshCookie, Value: s.refresh.Value})
				return record(http.HandlerFunc(in.module.LogOut), req).Code
			}
			in.exec(t, breakFunction)
			in.exec(t, "CREATE TRIGGER break BEFORE UPDATE ON sessions FOR EACH ROW EXECUTE FUNCTION break()")

			if code := in.leaveDuringTheRevocation(t, calls[flow]); code != statusClientClosedRequest {
				t.Errorf("status = %d, want %d", code, statusClientClosedRequest)
			}

			logs := in.logs.String()
			if !strings.Contains(logs, `"level":"ERROR"`) || !strings.Contains(logs, "SQLSTATE P0001") {
				t.Errorf("the log lacks the cause: %s", logs)
			}
			noSecrets(t, logs, newPassword, link, s.access.Value, s.refresh.Value, "broken on purpose", "$argon2id")
		})
	}
}

// AC-AUT-13: every flow of a password, those that succeed, are refused or fail,
// leaves no password, token, cookie, email or hash in the log, and no table
// holds a password or a token.
func TestNoSecretsInTheLogOrTheDatabase(t *testing.T) {
	const email = "recognizable-person@example.com"
	in := newInstance(t, nil)
	verification := in.signedUp(t, email)
	first := sessionOf(t, in.logIn(t, email, password))
	canceled := in.recoveryToken(t, email)
	link := in.recoveryToken(t, email)
	firstHash := in.text(t, passwordHashes)

	wantStatus(t, in.requestRecovery(t, "recognizable-unknown@example.com"), http.StatusAccepted)
	wantInvalidToken(t, in.reset(t, canceled, newPassword))
	wantStatus(t, in.reset(t, link, "short-secret"[:11]), http.StatusUnprocessableEntity)
	wantIncorrect(t, in.change(t, first.access, otherPassword, newPassword))
	wantCleared(t, in.reset(t, link, newPassword))
	wantInvalidToken(t, in.reset(t, link, newPassword))
	second := sessionOf(t, in.logIn(t, email, newPassword))
	wantCleared(t, in.change(t, second.access, newPassword, otherPassword))
	third := in.recoveryToken(t, email)
	in.exec(t, breakFunction)
	in.exec(t, "CREATE TRIGGER break BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION break()")
	wantStatus(t, in.reset(t, third, newPassword), http.StatusInternalServerError)
	wantStatus(t, in.change(t, second.access, otherPassword, newPassword), http.StatusInternalServerError)

	var account pgtype.UUID
	if err := in.pool.QueryRow(t.Context(), "SELECT id FROM users").Scan(&account); err != nil {
		t.Fatal(err)
	}
	// An email that the server refuses, quoting the address.
	in.smtp.rejectRecipient = true
	in.module.enqueue(t.Context(), message{kind: recoveryMessage, userID: account, to: email})
	in.module.Close(t.Context())

	logs := in.logs.String()
	for _, want := range []string{`"msg":"password reset failed"`, `"msg":"password change failed"`, "SMTP reply 550"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %s: %s", want, logs)
		}
	}
	secrets := []string{password, newPassword, otherPassword, verification, canceled, link, third,
		first.access.Value, first.refresh.Value, second.access.Value, second.refresh.Value}
	noSecrets(t, logs, append(slices.Clone(secrets), email, "recognizable-unknown", "short-secre",
		firstHash, "$argon2id", testJWTSecret, accessCookie+"=", refreshCookie+"=")...)

	tables := in.text(t, "SELECT string_agg(tablename, ',') FROM pg_tables "+
		"WHERE schemaname = 'public' AND tablename IN ('users', 'email_tokens', 'sessions', 'refresh_tokens')")
	for _, table := range strings.Split(tables, ",") {
		content := in.text(t, "SELECT string_agg(t::text, ';') FROM "+table+" t")
		for _, secret := range secrets {
			if strings.Contains(content, secret) || strings.Contains(content, hex.EncodeToString([]byte(secret))) {
				t.Errorf("%s holds a plain value: %s", table, content)
			}
		}
	}
}
