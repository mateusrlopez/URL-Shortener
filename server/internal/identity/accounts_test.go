package identity

import (
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

// AC-AUT-01: 12 to 128 characters, not bytes, with no composition rules.
func TestPasswordLength(t *testing.T) {
	in := newInstance(t, nil)
	for name, char := range map[string]string{"one byte": "a", "two bytes": "é", "four bytes": "🔑"} {
		for length, code := range map[int]problem.FieldErrorCode{
			11:  problem.FieldErrorCodeTooShort,
			12:  "",
			128: "",
			129: problem.FieldErrorCodeTooLong,
		} {
			email := strings.ReplaceAll(name, " ", "-") + "-" + strings.Repeat("x", length) + "@example.com"
			if length > 60 {
				email = strings.ReplaceAll(name, " ", "-") + "-" + map[int]string{128: "max", 129: "over"}[length] + "@example.com"
			}
			got := in.signUp(t, email, strings.Repeat(char, length))
			if code == "" {
				if got.status != http.StatusAccepted {
					t.Errorf("%s, %d characters: %d %s, want 202", name, length, got.status, got.body)
				}
				continue
			}
			wantProblem(t, got, http.StatusUnprocessableEntity, problem.ProblemCodeValidationFailed,
				problem.FieldError{Field: "password", Code: code})
			if n := in.count(t, "SELECT count(*) FROM users WHERE email = $1", email); n != 0 {
				t.Errorf("%s, %d characters: an account was created", name, length)
			}
		}
	}
}

// AC-AUT-01 and AC-AUT-02: what each operation refuses, always as
// application/problem+json.
func TestRefusedRequests(t *testing.T) {
	in := newInstance(t, nil)
	field := func(name string, code problem.FieldErrorCode) problem.FieldError {
		return problem.FieldError{Field: name, Code: code}
	}
	// 254 characters: a local part and a domain of long labels.
	long := strings.Repeat("a", 64) + "@" + strings.Repeat(strings.Repeat("b", 62)+".", 2)
	longest := long + strings.Repeat("c", 254-len(long))

	for _, path := range []string{signUpPath, resendPath} {
		email := func(value string) string {
			return jsonBody(t, map[string]any{"email": value, "password": password})
		}
		for value, code := range map[string]problem.FieldErrorCode{
			"":                             problem.FieldErrorCodeRequired,
			"   ":                          problem.FieldErrorCodeRequired,
			longest + "c":                  problem.FieldErrorCodeTooLong,
			"no-at-sign":                   problem.FieldErrorCodeInvalidFormat,
			"@example.com":                 problem.FieldErrorCodeInvalidFormat,
			"a@":                           problem.FieldErrorCodeInvalidFormat,
			"a b@example.com":              problem.FieldErrorCodeInvalidFormat,
			"Name <a@example.com>":         problem.FieldErrorCodeInvalidFormat,
			"<a@example.com>":              problem.FieldErrorCodeInvalidFormat,
			`"a b"@example.com`:            problem.FieldErrorCodeInvalidFormat,
			"a@example.com, b@example.com": problem.FieldErrorCodeInvalidFormat,
			// Header injection.
			"a@example.com\r\nBcc: b@example.com": problem.FieldErrorCodeInvalidFormat,
			"a@example.com\nSubject: injected":    problem.FieldErrorCodeInvalidFormat,
			// Not ASCII, including a letter that lowercases to one.
			"jos\u00e9@example.com": problem.FieldErrorCodeInvalidFormat,
			"\u212a@example.com":    problem.FieldErrorCodeInvalidFormat,
		} {
			wantProblem(t, in.send(t, http.MethodPost, path, email(value)),
				http.StatusUnprocessableEntity, problem.ProblemCodeValidationFailed, field("email", code))
		}
		wantStatus(t, in.send(t, http.MethodPost, path, email(longest)), http.StatusAccepted)
	}

	wantProblem(t, in.send(t, http.MethodPost, signUpPath, `{}`), http.StatusUnprocessableEntity,
		problem.ProblemCodeValidationFailed,
		field("email", problem.FieldErrorCodeRequired), field("password", problem.FieldErrorCodeRequired))
	wantProblem(t, in.send(t, http.MethodPost, signUpPath, `{"email":null,"password":""}`), http.StatusUnprocessableEntity,
		problem.ProblemCodeValidationFailed,
		field("email", problem.FieldErrorCodeRequired), field("password", problem.FieldErrorCodeRequired))
	wantProblem(t, in.send(t, http.MethodPost, resendPath, `{}`), http.StatusUnprocessableEntity,
		problem.ProblemCodeValidationFailed, field("email", problem.FieldErrorCodeRequired))

	for _, path := range []string{signUpPath, resendPath, verifyPathAPI} {
		for name, body := range map[string]string{
			"empty":         "",
			"not JSON":      "email=a@example.com",
			"cut short":     `{"email":"a@example.com"`,
			"null":          "null",
			"array":         "[]",
			"two objects":   "{}{}",
			"wrong type":    `{"email":1,"password":2,"token":3}`,
			"invalid UTF-8": "{\"email\":\"a@example.com\",\"password\":\"long enough \xff\",\"token\":\"\xff\"}",
			"too large":     `{"token":"x","email":"a@example.com","padding":"` + strings.Repeat("a", maxBodyBytes) + `"}`,
		} {
			t.Run(path+" "+name, func(t *testing.T) {
				wantProblem(t, in.send(t, http.MethodPost, path, body),
					http.StatusBadRequest, problem.ProblemCodeInvalidRequest)
			})
		}
	}
	wantProblem(t, in.send(t, http.MethodPost, verifyPathAPI, `{}`), http.StatusBadRequest, problem.ProblemCodeInvalidRequest)
}

func TestOperationsOfLaterSlices(t *testing.T) {
	in := newInstance(t, nil)
	for _, operation := range [][2]string{
		{http.MethodGet, "/api/v1/account"},
		{http.MethodPut, "/api/v1/account/password"},
		{http.MethodPost, "/api/v1/auth/login"},
		{http.MethodPost, "/api/v1/auth/logout"},
		{http.MethodPost, "/api/v1/auth/password-recovery"},
		{http.MethodPost, "/api/v1/auth/password-reset"},
		{http.MethodPost, "/api/v1/auth/refresh"},
	} {
		wantProblem(t, in.send(t, operation[0], operation[1], `{}`),
			http.StatusNotImplemented, problem.ProblemCodeInternalError)
	}
}

// AC-AUT-02 and AC-AUT-03: sign-up with a new, an unverified and a verified
// email answers the same, and never changes the password.
func TestSignUpByAccountState(t *testing.T) {
	in := newInstance(t, nil)
	const email = "person@example.com"
	hashOf := func() string { return in.text(t, "SELECT password_hash FROM users WHERE email = $1", email) }

	created := in.signUp(t, email, password)
	wantStatus(t, created, http.StatusAccepted)
	first := in.smtp.nextToken(t, email)
	hash := hashOf()

	again := in.signUp(t, email, "another fictitious password")
	second := in.smtp.nextToken(t, email)
	if got := hashOf(); got != hash {
		t.Error("the second sign-up changed the password of an unverified account")
	}
	// The new link cancels the earlier one.
	wantProblem(t, in.verify(t, first), http.StatusUnprocessableEntity, problem.ProblemCodeInvalidToken)
	wantStatus(t, in.verify(t, second), http.StatusNoContent)

	verified := in.signUp(t, email, "a third fictitious password")
	notice := in.smtp.next(t)
	if notice.to != email || !strings.Contains(notice.data, "already has an account") {
		t.Errorf("notice = %q to %q", notice.data, notice.to)
	}
	if strings.Contains(notice.data, "token") {
		t.Errorf("the notice carries a link: %q", notice.data)
	}
	if got := hashOf(); got != hash {
		t.Error("the second sign-up changed the password of a verified account")
	}

	if visible(again) != visible(created) || visible(verified) != visible(created) {
		t.Errorf("responses differ:\n%s\n%s\n%s", visible(created), visible(again), visible(verified))
	}
	if n := in.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("accounts = %d, want 1", n)
	}
	if ok, err := in.module.hasher.verify(t.Context(), hash, password); err != nil || !ok {
		t.Errorf("verify the first password = %v, %v", ok, err)
	}
	if n := in.count(t, "SELECT count(*) FROM users WHERE uuid_extract_version(id) = 7"); n != 1 {
		t.Error("the ID is not a UUID v7")
	}
	in.noMoreEmail(t)
}

// AC-AUT-01: case and surrounding spaces do not make another account.
func TestEmailIsNormalized(t *testing.T) {
	in := newInstance(t, nil)
	for _, email := range []string{"Person.Name@Example.com", "person.name@example.com", "  PERSON.NAME@EXAMPLE.COM \t"} {
		wantStatus(t, in.signUp(t, email, password), http.StatusAccepted)
		in.smtp.nextToken(t, "person.name@example.com")
	}
	wantStatus(t, in.resend(t, " Person.Name@EXAMPLE.com "), http.StatusAccepted)
	in.smtp.nextToken(t, "person.name@example.com")

	if got := in.text(t, "SELECT string_agg(email, ',') FROM users"); got != "person.name@example.com" {
		t.Errorf("stored emails = %q", got)
	}
}

// AC-AUT-02 and AC-AUT-03: resend in every state of the account.
func TestResend(t *testing.T) {
	in := newInstance(t, nil)
	const unverified, verified = "unverified@example.com", "verified@example.com"
	in.signUp(t, unverified, password)
	first := in.smtp.nextToken(t, unverified)
	in.signUp(t, verified, password)
	wantStatus(t, in.verify(t, in.smtp.nextToken(t, verified)), http.StatusNoContent)

	toUnverified := in.resend(t, unverified)
	wantStatus(t, toUnverified, http.StatusAccepted)
	second := in.smtp.nextToken(t, unverified)
	for _, email := range []string{verified, "unknown@example.com"} {
		if got := in.resend(t, email); visible(got) != visible(toUnverified) {
			t.Errorf("resend to %s differs:\n%s\n%s", email, visible(got), visible(toUnverified))
		}
	}
	wantProblem(t, in.verify(t, first), http.StatusUnprocessableEntity, problem.ProblemCodeInvalidToken)
	wantStatus(t, in.verify(t, second), http.StatusNoContent)
	if n := in.count(t, "SELECT count(*) FROM users"); n != 2 {
		t.Errorf("accounts = %d, want 2", n)
	}
	in.noMoreEmail(t)
}

// AC-AUT-02: the link works once, for 24 h.
func TestVerificationLink(t *testing.T) {
	in := newInstance(t, nil)
	const email = "person@example.com"
	in.signUp(t, email, password)
	token := in.smtp.nextToken(t, email)

	for _, unknown := range []string{"", "unknown", token + "x", strings.ToUpper(token)} {
		wantProblem(t, in.verify(t, unknown), http.StatusUnprocessableEntity, problem.ProblemCodeInvalidToken)
	}
	// A GET, such as an automatic preview, consumes nothing.
	wantStatus(t, in.send(t, http.MethodGet, verifyPathAPI+"?token="+token, ""), http.StatusMethodNotAllowed)

	// Expired at the exact instant.
	in.clock.Set(issued.Add(24 * time.Hour))
	wantProblem(t, in.verify(t, token), http.StatusUnprocessableEntity, problem.ProblemCodeInvalidToken)
	if n := in.count(t, "SELECT count(*) FROM users WHERE verified_at IS NOT NULL"); n != 0 {
		t.Fatal("an expired token verified the account")
	}

	lastInstant := issued.Add(24*time.Hour - time.Microsecond)
	in.clock.Set(lastInstant)
	wantStatus(t, in.verify(t, token), http.StatusNoContent)
	wantProblem(t, in.verify(t, token), http.StatusUnprocessableEntity, problem.ProblemCodeInvalidToken)

	var verifiedAt, usedAt time.Time
	err := in.pool.QueryRow(t.Context(),
		"SELECT verified_at, used_at FROM users JOIN email_tokens ON user_id = id").Scan(&verifiedAt, &usedAt)
	if err != nil || !verifiedAt.Equal(lastInstant) || !usedAt.Equal(lastInstant) {
		t.Errorf("verified at %v, used at %v, %v; want %v", verifiedAt, usedAt, err, lastInstant)
	}
}

// inParallel releases n calls at once.
func inParallel(n int, call func(i int)) {
	start := make(chan struct{})
	var calls sync.WaitGroup
	for i := range n {
		calls.Go(func() {
			<-start
			call(i)
		})
	}
	close(start)
	calls.Wait()
}

// AC-AUT-02: of concurrent requests with one token, one succeeds.
func TestVerificationLinkUsedConcurrently(t *testing.T) {
	in := newInstance(t, nil)
	for round := range 5 {
		email := strings.Repeat("r", round+1) + "@example.com"
		in.signUp(t, email, password)
		token := in.smtp.nextToken(t, email)

		statuses := make([]int, 10)
		inParallel(len(statuses), func(i int) { statuses[i] = in.verify(t, token).status })

		counts := map[int]int{}
		for _, status := range statuses {
			counts[status]++
		}
		if counts[http.StatusNoContent] != 1 || counts[http.StatusUnprocessableEntity] != len(statuses)-1 {
			t.Fatalf("statuses = %v, want one 204 and the rest 422", counts)
		}
	}
}

// AC-AUT-01 and AC-AUT-03: concurrent sign-ups with one email create one
// account, with one link that works.
func TestConcurrentSignUps(t *testing.T) {
	in := newInstance(t, nil)
	const email, n = "person@example.com", 12

	responses := make([]response, n)
	inParallel(n, func(i int) { responses[i] = in.signUp(t, email, password) })

	for _, got := range responses {
		wantStatus(t, got, http.StatusAccepted)
		if visible(got) != visible(responses[0]) {
			t.Errorf("responses differ:\n%s\n%s", visible(got), visible(responses[0]))
		}
	}
	if got := in.count(t, "SELECT count(*) FROM users"); got != 1 {
		t.Errorf("accounts = %d, want 1", got)
	}
	onlyOneLinkWorks(t, in, email, n)
}

// AC-AUT-02: concurrent resends leave exactly one valid link.
func TestConcurrentResends(t *testing.T) {
	in := newInstance(t, nil)
	const email, n = "person@example.com", 20
	in.signUp(t, email, password)
	first := in.smtp.nextToken(t, email)

	inParallel(n, func(int) { wantStatus(t, in.resend(t, email), http.StatusAccepted) })

	onlyOneLinkWorks(t, in, email, n)
	wantProblem(t, in.verify(t, first), http.StatusUnprocessableEntity, problem.ProblemCodeInvalidToken)
}

// onlyOneLinkWorks reads n verification emails and tries each link.
func onlyOneLinkWorks(t *testing.T, in *instance, email string, n int) {
	t.Helper()
	tokens := make([]string, n)
	for i := range tokens {
		tokens[i] = in.smtp.nextToken(t, email)
	}
	if got := in.count(t, "SELECT count(*) FROM email_tokens WHERE used_at IS NULL"); got != 1 {
		t.Errorf("unused tokens = %d, want 1", got)
	}
	working := 0
	for _, token := range tokens {
		switch got := in.verify(t, token); got.status {
		case http.StatusNoContent:
			working++
		case http.StatusUnprocessableEntity:
		default:
			t.Errorf("verify = %d %s", got.status, got.body)
		}
	}
	if working != 1 {
		t.Errorf("links that work = %d, want 1", working)
	}
}

// AC-AUT-02: a verification at the same time as a new link succeeds or gets
// 422, with no other error.
func TestVerificationDuringAResend(t *testing.T) {
	in := newInstance(t, nil)
	outcomes := map[int]int{}
	for round := range 40 {
		email := strings.Repeat("r", round+1) + "@example.com"
		in.signUp(t, email, password)
		token := in.smtp.nextToken(t, email)
		var id pgtype.UUID
		if err := in.pool.QueryRow(t.Context(), "SELECT id FROM users WHERE email = $1", email).Scan(&id); err != nil {
			t.Fatalf("read the account: %v", err)
		}

		var status int
		var created error
		inParallel(2, func(i int) {
			if i == 0 {
				status = in.verify(t, token).status
				return
			}
			// What the worker does for a resend, without the queue in between.
			_, created = in.module.newToken(t.Context(), id, purposeVerification, verificationTTL)
		})
		outcomes[status]++
		unused := in.count(t, "SELECT count(*) FROM email_tokens WHERE user_id = $1 AND used_at IS NULL", id)
		switch {
		// The new link came first and canceled the old one.
		case status == http.StatusUnprocessableEntity && created == nil && unused == 1:
		// The verification came first. The new token is not created, unless it
		// started before the account was verified.
		case status == http.StatusNoContent && created == nil && unused == 1:
		case status == http.StatusNoContent && errors.Is(created, errAlreadyVerified) && unused == 0:
		default:
			t.Fatalf("verify = %d, newToken = %v, unused tokens = %d", status, created, unused)
		}
	}
	t.Logf("outcomes by status: %v", outcomes)
}

// AC-AUT-02: a new link leaves the tokens of other accounts and of other
// purposes as they are.
func TestNewLinkCancelsOnlyItsOwnKind(t *testing.T) {
	in := newInstance(t, nil)
	const one, other = "one@example.com", "other@example.com"
	in.signUp(t, one, password)
	in.smtp.nextToken(t, one)
	in.signUp(t, other, password)
	othersToken := in.smtp.nextToken(t, other)

	var id pgtype.UUID
	if err := in.pool.QueryRow(t.Context(), "SELECT id FROM users WHERE email = $1", one).Scan(&id); err != nil {
		t.Fatalf("read the account: %v", err)
	}
	const recovery tokenPurpose = "password_recovery"
	if _, err := in.module.newToken(t.Context(), id, recovery, time.Hour); err != nil {
		t.Fatalf("newToken: %v", err)
	}
	rows := func(where string) string {
		return in.text(t, "SELECT string_agg(t::text, ';' ORDER BY t::text) FROM email_tokens t WHERE "+where)
	}
	untouched := "purpose = 'password_recovery' OR user_id <> (SELECT id FROM users WHERE email = 'one@example.com')"
	before := rows(untouched)

	in.resend(t, one)
	token := in.smtp.nextToken(t, one)

	if after := rows(untouched); after != before {
		t.Errorf("other tokens changed:\n%s\n%s", before, after)
	}
	// A token of another purpose does not verify an email, and a recovery
	// link does not cancel a verification link.
	recoveryToken, err := in.module.newToken(t.Context(), id, recovery, time.Hour)
	if err != nil {
		t.Fatalf("newToken: %v", err)
	}
	wantProblem(t, in.verify(t, recoveryToken), http.StatusUnprocessableEntity, problem.ProblemCodeInvalidToken)
	wantStatus(t, in.verify(t, token), http.StatusNoContent)
	wantStatus(t, in.verify(t, othersToken), http.StatusNoContent)
}

// AC-AUT-02: a link that waited while its account was verified is not sent.
// Tokens of other purposes are created for verified accounts as for any other.
func TestNoVerificationForAVerifiedAccount(t *testing.T) {
	in := newInstance(t, nil)
	const email = "person@example.com"
	in.signUp(t, email, password)
	wantStatus(t, in.verify(t, in.smtp.nextToken(t, email)), http.StatusNoContent)
	var id pgtype.UUID
	if err := in.pool.QueryRow(t.Context(), "SELECT id FROM users").Scan(&id); err != nil {
		t.Fatalf("read the account: %v", err)
	}

	// Queued before the verification, delivered after it.
	in.module.enqueue(t.Context(), message{kind: verificationMessage, userID: id, to: email})
	in.noMoreEmail(t)

	if n := in.count(t, "SELECT count(*) FROM email_tokens"); n != 1 {
		t.Errorf("tokens = %d, want only the used one", n)
	}
	if _, err := in.module.newToken(t.Context(), id, "password_recovery", time.Hour); err != nil {
		t.Errorf("recovery token of a verified account: %v", err)
	}
	if n := in.count(t, "SELECT count(*) FROM email_tokens WHERE purpose = 'password_recovery'"); n != 1 {
		t.Errorf("recovery tokens = %d, want 1", n)
	}
}

// AC-AUT-13: no table holds a password or a token, only hashes.
func TestOnlyHashesAreStored(t *testing.T) {
	in := newInstance(t, nil)
	const email = "person@example.com"
	in.signUp(t, email, password)
	first := in.smtp.nextToken(t, email)
	wantStatus(t, in.verify(t, first), http.StatusNoContent)

	tables := in.text(t, "SELECT string_agg(tablename, ',' ORDER BY tablename) FROM pg_tables "+
		"WHERE schemaname = 'public' AND tablename <> 'goose_db_version'")
	for _, table := range strings.Split(tables, ",") {
		if in.count(t, "SELECT count(*) FROM "+table) == 0 {
			continue
		}
		content := in.text(t, "SELECT string_agg(t::text, ';') FROM "+table+" t")
		for _, secret := range []string{password, first} {
			// As text, or as the bytes of a bytea column.
			if strings.Contains(content, secret) || strings.Contains(content, hex.EncodeToString([]byte(secret))) {
				t.Errorf("%s holds a plain value: %s", table, content)
			}
		}
	}
	hash := in.text(t, "SELECT password_hash FROM users")
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("password hash = %q", hash)
	}
}
