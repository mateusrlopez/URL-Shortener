package identity

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// rounds is how many times each race is run.
const rounds = 15

// begin starts a transaction that stands for a request in progress.
func (in *instance) begin(t *testing.T, queries ...string) pgx.Tx {
	t.Helper()
	tx, err := in.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) })
	for _, query := range queries {
		if _, err := tx.Exec(t.Context(), query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	return tx
}

// waiting runs call in the background and returns once it waits for a lock. It
// fails the test if call ends without waiting.
func waiting[T any](t *testing.T, in *instance, call func() T) <-chan T {
	t.Helper()
	answer := make(chan T, 1)
	go func() { answer <- call() }()
	const locked = "SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()"
	for deadline := time.Now().Add(waitLimit); in.count(t, locked) == 0; time.Sleep(5 * time.Millisecond) {
		select {
		case <-answer:
			t.Fatal("it did not wait")
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("it neither waited nor ended")
		}
	}
	return answer
}

func commit(t *testing.T, tx pgx.Tx) {
	t.Helper()
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// A login that checked the password while it was being changed creates no
// session: the change committed first, and the password it checked is gone.
func TestLogInDuringAChangeOfPassword(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	replaced := in.module.dummyHash
	tx := in.begin(t, "UPDATE users SET password_hash = '"+replaced+"'")

	answer := waiting(t, in, func() response { return in.logIn(t, person, password) })
	commit(t, tx)

	got := <-answer
	wantStatus(t, got, http.StatusUnauthorized)
	wantNoCookies(t, got)
	if n := in.count(t, "SELECT count(*) FROM sessions"); n != 0 {
		t.Errorf("sessions = %d, want 0", n)
	}
	// Same answer as a wrong password.
	if wrong := in.logIn(t, person, "a wrong password"); visible(got) != visible(wrong) {
		t.Errorf("%s\nwant\n%s", visible(got), visible(wrong))
	}
}

// AC-AUT-11: a session that a login was creating when the password changed is
// revoked, because the change waits for it before it revokes.
func TestChangeWaitsForALogInInProgress(t *testing.T) {
	for _, flow := range []string{"change", "reset"} {
		t.Run(flow, func(t *testing.T) {
			in := newInstance(t, nil)
			in.signedUp(t, person)
			s := sessionOf(t, in.logIn(t, person, password))
			link := in.recoveryToken(t, person)
			tx := in.begin(t, "SELECT id FROM users FOR SHARE",
				"INSERT INTO sessions (user_id, created_at, last_used_at) SELECT id, now(), now() FROM users")

			call := in.flows(t, s, link)[flow]
			answer := waiting(t, in, func() int { return call(t.Context()) })
			commit(t, tx)

			if code := <-answer; code != http.StatusNoContent {
				t.Fatalf("%s = %d", flow, code)
			}
			if n := in.count(t, liveSessions); n != 0 {
				t.Errorf("live sessions = %d, want 0", n)
			}
		})
	}
}

// AC-AUT-09: a recovery link being created when the password changes does not outlive the
// change: one of the two waits for the other.
func TestRecoveryLinkDuringAChange(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	var account pgtype.UUID
	if err := in.pool.QueryRow(t.Context(), "SELECT id FROM users").Scan(&account); err != nil {
		t.Fatal(err)
	}

	// The link is being created first: the change waits and cancels it.
	tx := in.begin(t, "SELECT id FROM users FOR SHARE",
		`INSERT INTO email_tokens (hash, user_id, purpose, expires_at)
			SELECT sha256('link'), id, 'password_recovery', '2030-01-01' FROM users`)
	call := in.flows(t, s, "")["change"]
	code := waiting(t, in, func() int { return call(t.Context()) })
	commit(t, tx)
	if got := <-code; got != http.StatusNoContent {
		t.Fatalf("change = %d", got)
	}
	wantInvalidToken(t, in.reset(t, "link", otherPassword))

	// The change is first: the link is created after it commits, and works.
	tx = in.begin(t, "UPDATE users SET password_hash = password_hash")
	type created struct {
		token string
		err   error
	}
	answer := waiting(t, in, func() created {
		token, err := in.module.newToken(t.Context(), account, purposeRecovery, recoveryTTL)
		return created{token, err}
	})
	commit(t, tx)
	link := <-answer
	if link.err != nil {
		t.Fatal(link.err)
	}
	wantCleared(t, in.reset(t, link.token, otherPassword))
}

// wantNoSessionFromBefore checks that none of the sessions, and none that the
// answers opened, can be refreshed.
func wantNoSessionFromBefore(t *testing.T, in *instance, sessions []session, answers []response) {
	t.Helper()
	for _, got := range answers {
		if got.status >= http.StatusInternalServerError {
			t.Errorf("answer = %d %s", got.status, got.body)
		}
		if token := got.cookie(refreshCookie); token.Value != "" {
			sessions = append(sessions, session{refresh: token})
		}
	}
	for _, s := range sessions {
		wantSessionEnded(t, in.refresh(t, s.refresh))
	}
	if n := in.count(t, liveSessions); n != 0 {
		t.Errorf("live sessions = %d, want 0", n)
	}
}

// AC-AUT-11: logins with the old password and refreshes that race with a change
// leave no session alive, on either instance.
func TestLogInAndRefreshRacingWithAChange(t *testing.T) {
	a, b := twoInstances(t)
	a.signedUp(t, person)
	current, next := password, newPassword
	for range rounds {
		first := sessionOf(t, a.logIn(t, person, current))
		second := sessionOf(t, b.logIn(t, person, current))

		var changed response
		calls := []func() response{func() response {
			changed = a.change(t, first.access, current, next)
			return changed
		}}
		old := current
		for i := range 3 {
			in := []*instance{a, b}[i%2]
			calls = append(calls, func() response { return in.logIn(t, person, old) })
		}
		calls = append(calls,
			func() response { return a.refresh(t, first.refresh) },
			func() response { return b.refresh(t, second.refresh) })
		answers := together(calls...)

		wantCleared(t, changed)
		wantNoSessionFromBefore(t, b, []session{first, second}, answers)
		current, next = next, current
	}
}

// AC-AUT-10: of two changes with the same current password, exactly one wins.
func TestConcurrentChanges(t *testing.T) {
	a, b := twoInstances(t)
	a.signedUp(t, person)
	current := password
	for round := range rounds {
		s := sessionOf(t, a.logIn(t, person, current))
		n := strconv.Itoa(round)
		passwords := []string{newPassword + n, otherPassword + n}
		answers := together(
			func() response { return a.change(t, s.access, current, passwords[0]) },
			func() response { return b.change(t, s.access, current, passwords[1]) })

		var winners []string
		for i, got := range answers {
			switch got.status {
			case http.StatusNoContent:
				winners = append(winners, passwords[i])
			default:
				wantIncorrect(t, got)
			}
		}
		if len(winners) != 1 {
			t.Fatalf("winners = %d, want 1: %v", len(winners), answers)
		}
		current = winners[0]
		sessionOf(t, b.logIn(t, person, current))
	}
}

// AC-AUT-09: of two resets with one token, exactly one succeeds.
func TestConcurrentResets(t *testing.T) {
	a, b := twoInstances(t)
	a.signedUp(t, person)
	for range rounds {
		link := a.recoveryToken(t, person)
		answers := together(
			func() response { return a.reset(t, link, newPassword) },
			func() response { return b.reset(t, link, otherPassword) })
		winner := ""
		switch {
		case answers[0].status == http.StatusNoContent:
			winner = newPassword
			wantInvalidToken(t, answers[1])
		case answers[1].status == http.StatusNoContent:
			winner = otherPassword
			wantInvalidToken(t, answers[0])
		default:
			t.Fatalf("no reset succeeded: %v", answers)
		}
		sessionOf(t, a.logIn(t, person, winner))
	}
}

// AC-AUT-10 and AC-AUT-11: a change and a reset that race, with logins,
// refreshes, logouts and a new link around them, take turns without a deadlock.
// Exactly one of the two sets the password, and no session from before lives.
func TestChangeRacingWithAReset(t *testing.T) {
	a, b := twoInstances(t)
	a.signedUp(t, person)
	current := password
	changes := 0
	for round := range rounds {
		first := sessionOf(t, a.logIn(t, person, current))
		second := sessionOf(t, b.logIn(t, person, current))
		link := a.recoveryToken(t, person)
		// New in every round, so that the old password never becomes right again.
		n := strconv.Itoa(round)
		byChange, byReset := newPassword+n, otherPassword+n

		old := current
		calls := []func() response{
			func() response { return a.change(t, first.access, old, byChange) },
			func() response { return b.reset(t, link, byReset) },
			func() response { return a.logIn(t, person, old) },
			func() response { return b.refresh(t, first.refresh) },
			func() response { return a.logOut(t, second.refresh) },
		}
		// A new link cancels the one of the reset, which then cannot win, so it
		// is asked for in some rounds only.
		asks := round%3 == 0
		if asks {
			calls = append(calls, func() response { return b.requestRecovery(t, person) })
		}
		answers := together(calls...)

		changed, reset := answers[0], answers[1]
		switch {
		case changed.status == http.StatusNoContent:
			current = byChange
			changes++
			wantInvalidToken(t, reset)
		case reset.status == http.StatusNoContent:
			current = byReset
			wantIncorrect(t, changed)
		default:
			t.Fatalf("neither succeeded: %v %v", changed, reset)
		}
		// The logout answers with cleared cookies, which open no session.
		wantNoSessionFromBefore(t, a, []session{first, second}, answers)
		if asks {
			a.smtp.next(t)
		}
		sessionOf(t, b.logIn(t, person, current))
		// The one of the last login must not be counted in the next round.
		a.exec(t, "UPDATE sessions SET revoked_at = now() WHERE revoked_at IS NULL")
	}
	t.Logf("the change won %d rounds, the reset %d", changes, rounds-changes)
}
