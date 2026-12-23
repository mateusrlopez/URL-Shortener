package identity

import (
	"crypto/sha256"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/mateusrlopez/URL-Shortener/server/internal/identity/internal/db"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

// The handlers that say nothing about whether an email has an account
// (AC-AUT-03) do the same work in the request in every case. Work that differs
// runs in the background.

// SignUp creates an account and sends its verification link. For an email that
// has an account, it changes nothing: an unverified account gets a new link,
// and a verified one a notice.
func (m *Module) SignUp(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    *string `json:"email"`
		Password *string `json:"password"`
	}
	if !decode(w, r, &body) {
		return
	}
	var fields []problem.FieldError
	email := checkEmail(body.Email, &fields)
	password := checkNewPassword(body.Password, &fields)
	if len(fields) > 0 {
		writeValidationFailed(w, fields)
		return
	}

	hash, err := m.hasher.hash(r.Context(), password)
	if err != nil {
		m.fail(w, r, "sign-up", "hash the password", err)
		return
	}
	user, err := m.queries.UpsertUser(r.Context(), db.UpsertUserParams{Email: email, PasswordHash: hash})
	if err != nil {
		m.fail(w, r, "sign-up", "store the account", err)
		return
	}

	kind := verificationMessage
	if user.VerifiedAt != nil {
		kind = accountExistsMessage
	}
	m.enqueue(r.Context(), message{kind: kind, userID: user.ID, to: email})
	w.WriteHeader(http.StatusAccepted)
}

// ResendVerification sends a new link to an unverified account, which cancels
// the earlier ones.
func (m *Module) ResendVerification(w http.ResponseWriter, r *http.Request) {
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
		m.fail(w, r, "resend", "read the account", err)
		return
	case user.VerifiedAt == nil:
		m.enqueue(r.Context(), message{kind: verificationMessage, userID: user.ID, to: email})
	}
	w.WriteHeader(http.StatusAccepted)
}

// VerifyEmail consumes the token of a verification link.
func (m *Module) VerifyEmail(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token *string `json:"token"`
	}
	if !decode(w, r, &body) {
		return
	}
	// The contract has no validation_failed here: a body without the property
	// is malformed.
	if body.Token == nil {
		writeInvalidRequest(w)
		return
	}

	hash := sha256.Sum256([]byte(*body.Token))
	_, err := m.queries.VerifyEmail(r.Context(), db.VerifyEmailParams{Now: m.clock(), Hash: hash[:]})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeProblem(w, http.StatusUnprocessableEntity, problem.ProblemCodeInvalidToken, nil)
	case err != nil:
		m.fail(w, r, "email verification", "consume the token", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// The operations below belong to later slices.

// GetAccount is not implemented yet.
func (m *Module) GetAccount(w http.ResponseWriter, _ *http.Request) { writeNotImplemented(w) }

// ChangePassword is not implemented yet.
func (m *Module) ChangePassword(w http.ResponseWriter, _ *http.Request) { writeNotImplemented(w) }

// LogIn is not implemented yet.
func (m *Module) LogIn(w http.ResponseWriter, _ *http.Request) { writeNotImplemented(w) }

// LogOut is not implemented yet.
func (m *Module) LogOut(w http.ResponseWriter, _ *http.Request) { writeNotImplemented(w) }

// RefreshSession is not implemented yet.
func (m *Module) RefreshSession(w http.ResponseWriter, _ *http.Request) { writeNotImplemented(w) }

// RequestPasswordRecovery is not implemented yet.
func (m *Module) RequestPasswordRecovery(w http.ResponseWriter, _ *http.Request) {
	writeNotImplemented(w)
}

// ResetPassword is not implemented yet.
func (m *Module) ResetPassword(w http.ResponseWriter, _ *http.Request) { writeNotImplemented(w) }
