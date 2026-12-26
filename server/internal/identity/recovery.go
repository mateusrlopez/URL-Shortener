package identity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/identity/internal/db"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

// Lock order. A transaction or statement that locks more than one of these
// takes them in this order, so that login, refresh, logout, change, reset and
// the creation of a recovery link cannot deadlock:
//
//  1. the row of users: FOR SHARE by a login and by a new recovery link, and
//     by the update of the password in a change or a reset;
//  2. the recovery token of the account, in email_tokens;
//  3. rows of sessions.
//
// A refresh and a logout lock one session and then nothing that a holder of
// the others could have. Only the holder of the row of users locks several
// sessions. A sign-up, for an account that exists, and a change of name lock the
// row of users and nothing else. The verification of an email locks its token before the row of
// users, but nothing that holds that row locks a verification token. That is
// why ReplaceRecoveryToken is not merged with ReplaceEmailToken: one query for
// both would hold the row of users before a verification token, the reverse of
// VerifyEmail, and the two could deadlock.

// RequestPasswordRecovery sends a recovery link to the account of the email,
// verified or not (AC-AUT-09). The answer and the work of the request are the
// same without an account, and no email is sent then (AC-AUT-03).
func (m *Module) RequestPasswordRecovery(w http.ResponseWriter, r *http.Request) {
	if m.limited(w, r, recoveryRoute) {
		return
	}
	var body struct {
		Email *string `json:"email"`
	}
	if !decode(w, r, &body) {
		return
	}
	var fields []problem.FieldError
	email := checkEmail(body.Email, &fields)
	if len(fields) > 0 {
		writeValidationFailed(w, fields)
		return
	}

	// Read in the request, so that a database that is down is reported.
	user, err := m.queries.GetUserByEmail(r.Context(), email)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		m.fail(w, r, "password recovery", "read the account", err)
		return
	default:
		m.enqueue(r.Context(), message{kind: recoveryMessage, userID: user.ID, to: email, firstName: user.FirstName})
	}
	w.WriteHeader(http.StatusAccepted)
}

// errInvalidToken is a recovery token that does not work.
var errInvalidToken = errors.New("the recovery token does not work")

// ResetPassword sets a new password with the token of a recovery link, marks
// the email as verified and revokes every session of the account (AC-AUT-11).
// A verification link still unused is left as it is: it keeps answering 204
// until it expires, and changes nothing.
func (m *Module) ResetPassword(w http.ResponseWriter, r *http.Request) {
	if m.limited(w, r, resetRoute) {
		return
	}
	var body struct {
		Token    *string `json:"token"`
		Password *string `json:"password"`
	}
	if !decode(w, r, &body) {
		return
	}
	// As in VerifyEmail, a body without the token is malformed.
	if body.Token == nil {
		writeInvalidRequest(w)
		return
	}
	var fields []problem.FieldError
	password := checkNewPassword("password", body.Password, &fields)
	if len(fields) > 0 {
		writeValidationFailed(w, fields)
		return
	}

	// Only so that no password is hashed for a token that does not work.
	tokenHash := hashToken(*body.Token)
	user, err := m.queries.GetRecoveryTokenAccount(r.Context(),
		db.GetRecoveryTokenAccountParams{Hash: tokenHash, Now: m.clock()})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeInvalidToken(w)
		return
	case err != nil:
		m.fail(w, r, "password reset", "read the token", err)
		return
	}
	hash, err := m.hasher.hash(r.Context(), password)
	if err != nil {
		m.fail(w, r, "password reset", "hash the password", err)
		return
	}

	err = m.replacePassword(r.Context(), user, func(ctx context.Context, queries *db.Queries, now time.Time) error {
		if err := queries.ResetPassword(ctx,
			db.ResetPasswordParams{PasswordHash: hash, Now: now, ID: user}); err != nil {
			return err
		}
		// Decides whether the token works. If not, the password and the
		// verification are rolled back.
		consumed, err := queries.ConsumeRecoveryToken(ctx,
			db.ConsumeRecoveryTokenParams{Now: now, Hash: tokenHash, UserID: user})
		if err == nil && consumed == 0 {
			err = errInvalidToken
		}
		return err
	})
	switch {
	case errors.Is(err, errInvalidToken):
		writeInvalidToken(w)
	case err != nil:
		m.fail(w, r, "password reset", "change the password", err)
	default:
		clearSessionCookies(w)
		w.WriteHeader(http.StatusNoContent)
	}
}

// ChangePassword sets a new password for who knows the current one, and revokes
// every session of the account (AC-AUT-10, AC-AUT-11). Like any request with an
// access token, one of a session already revoked is accepted until it expires,
// and the current password is still required.
//
// The limit comes after the session is checked: a request without a valid one
// gets its 401 and does not count.
func (m *Module) ChangePassword(w http.ResponseWriter, r *http.Request) {
	m.RequireAccount(http.HandlerFunc(m.changePassword)).ServeHTTP(w, r)
}

// errPasswordChanged is a current password that stopped being the current one
// while the request was served.
var errPasswordChanged = errors.New("the password changed meanwhile")

func (m *Module) changePassword(w http.ResponseWriter, r *http.Request) {
	if m.limited(w, r, changeRoute) {
		return
	}
	var body struct {
		CurrentPassword *string `json:"currentPassword"`
		NewPassword     *string `json:"newPassword"`
	}
	if !decode(w, r, &body) {
		return
	}
	// Both fields are checked before the current password, so that the two
	// codes of the contract never come together.
	var fields []problem.FieldError
	if body.CurrentPassword == nil || *body.CurrentPassword == "" {
		fields = append(fields, problem.FieldError{Field: "currentPassword", Code: problem.FieldErrorCodeRequired})
	}
	password := checkNewPassword("newPassword", body.NewPassword, &fields)
	if len(fields) > 0 {
		writeValidationFailed(w, fields)
		return
	}

	account, _ := AccountID(r.Context())
	checked, err := m.queries.GetPasswordHash(r.Context(), account)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeUnauthenticated(w)
		return
	case err != nil:
		m.fail(w, r, "password change", "read the account", err)
		return
	}
	// No password is that long. Its length is no secret, so nothing is computed.
	if utf8.RuneCountInString(*body.CurrentPassword) > maxPasswordLength {
		writeCurrentPasswordIncorrect(w)
		return
	}
	// The two computations take their turns one after the other, never holding
	// one while waiting for the other.
	match, err := m.hasher.verify(r.Context(), checked, *body.CurrentPassword)
	if err != nil {
		m.fail(w, r, "password change", "check the password", err)
		return
	}
	if !match {
		writeCurrentPasswordIncorrect(w)
		return
	}
	hash, err := m.hasher.hash(r.Context(), password)
	if err != nil {
		m.fail(w, r, "password change", "hash the password", err)
		return
	}

	err = m.replacePassword(r.Context(), account, func(ctx context.Context, queries *db.Queries, now time.Time) error {
		replaced, err := queries.ReplacePassword(ctx,
			db.ReplacePasswordParams{PasswordHash: hash, ID: account, CheckedHash: checked})
		if err != nil {
			return err
		}
		if replaced == 0 {
			return errPasswordChanged
		}
		// A link already sent must not set the password again after this
		// change. One asked for before it and still waiting to be sent has no
		// token yet: it is created later and works, which gives nothing away,
		// since it only reaches the owner of the mailbox.
		return queries.CancelRecoveryTokens(ctx, db.CancelRecoveryTokensParams{Now: now, UserID: account})
	})
	switch {
	case errors.Is(err, errPasswordChanged):
		writeCurrentPasswordIncorrect(w)
	case err != nil:
		m.fail(w, r, "password change", "change the password", err)
	default:
		clearSessionCookies(w)
		w.WriteHeader(http.StatusNoContent)
	}
}

// replacePassword runs update, which writes the new password first, and then
// revokes every session of the account, in one transaction: there is never a
// new password with a live old session, nor the reverse. An error of update
// rolls everything back.
//
// The change is decided by now, so the client leaving does not stop it. The
// time limits of the pool still apply.
func (m *Module) replacePassword(ctx context.Context, account pgtype.UUID,
	update func(context.Context, *db.Queries, time.Time) error,
) error {
	ctx = context.WithoutCancel(ctx)
	// Each statement must see what was committed before it started: the
	// revocation, a session that a login committed while the update waited.
	tx, err := m.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// Does nothing after a commit.
	defer func() { _ = tx.Rollback(ctx) }()
	queries := m.queries.WithTx(tx)

	now := m.clock()
	if err := update(ctx, queries, now); err != nil {
		return err
	}
	if err := queries.RevokeSessionsOfAccount(ctx,
		db.RevokeSessionsOfAccountParams{Now: now, UserID: account}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func writeInvalidToken(w http.ResponseWriter) {
	writeProblem(w, http.StatusUnprocessableEntity, problem.ProblemCodeInvalidToken, nil)
}

func writeCurrentPasswordIncorrect(w http.ResponseWriter) {
	writeProblem(w, http.StatusUnprocessableEntity, problem.ProblemCodeCurrentPasswordIncorrect, nil)
}
