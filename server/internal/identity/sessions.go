package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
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

const (
	// idleTTL is how long a session lasts without use, and sessionTTL how long
	// it lasts after login at most (AC-AUT-05). At either limit it has ended.
	idleTTL    = 7 * 24 * time.Hour
	sessionTTL = 30 * 24 * time.Hour
	// reuseTolerance is how long after its first use a refresh token still
	// works, at exactly that long included (AC-AUT-06, AC-AUT-07).
	reuseTolerance = 10 * time.Second
)

// Every time of a session is read from the clock of one instance, the one that
// serves the request (Module.clock), never from the database. Instances whose
// clocks differ shift the 10 s, 7 days, 30 days and 15 min by that difference.

// sessionEnd is when a session ends unless it is used again.
func sessionEnd(createdAt, lastUsedAt time.Time) time.Time {
	end := createdAt.Add(sessionTTL)
	if idle := lastUsedAt.Add(idleTTL); idle.Before(end) {
		return idle
	}
	return end
}

// newRefreshToken returns a token of tokenBytes of randomness, and the hash
// that is stored in its place.
func newRefreshToken() (token string, hash []byte) {
	random := make([]byte, tokenBytes)
	// Never fails: it ends the program instead.
	_, _ = rand.Read(random)
	token = base64.RawURLEncoding.EncodeToString(random)
	return token, hashToken(token)
}

func hashToken(token string) []byte {
	hash := sha256.Sum256([]byte(token))
	return hash[:]
}

// LogIn starts a session. Accounts whose email is not verified can log in.
func (m *Module) LogIn(w http.ResponseWriter, r *http.Request) {
	if m.limited(w, r, loginRoute) {
		return
	}
	var body struct {
		Email    *string `json:"email"`
		Password *string `json:"password"`
	}
	if !decode(w, r, &body) {
		return
	}
	var fields []problem.FieldError
	email := checkEmail(body.Email, &fields)
	// Only its presence is checked: a password of any length that is not the
	// one of the account is a wrong one (AC-AUT-03).
	if body.Password == nil || *body.Password == "" {
		fields = append(fields, problem.FieldError{Field: "password", Code: problem.FieldErrorCodeRequired})
	}
	if len(fields) > 0 {
		writeValidationFailed(w, fields)
		return
	}

	user, err := m.queries.GetUserForLogin(r.Context(), email)
	known := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		m.fail(w, r, "login", "read the account", err)
		return
	}
	// An unknown email and a password too long to be anyone's cost one
	// computation too, so that the time of the answer tells them apart from a
	// wrong password no more than its content does.
	comparable := known && utf8.RuneCountInString(*body.Password) <= maxPasswordLength
	stored := m.dummyHash
	if comparable {
		stored = user.PasswordHash
	}
	match, err := m.hasher.verify(r.Context(), stored, *body.Password)
	if err != nil {
		m.fail(w, r, "login", "check the password", err)
		return
	}
	if !comparable || !match {
		writeProblem(w, http.StatusUnauthorized, problem.ProblemCodeInvalidCredentials, nil)
		return
	}

	now := m.clock()
	token, hash := newRefreshToken()
	session, err := m.queries.CreateSession(r.Context(), db.CreateSessionParams{
		UserID: user.ID, PasswordHash: user.PasswordHash, Now: now, Hash: hash,
	})
	// The password changed while it was checked: it is a wrong one now.
	if errors.Is(err, pgx.ErrNoRows) {
		writeProblem(w, http.StatusUnauthorized, problem.ProblemCodeInvalidCredentials, nil)
		return
	}
	if err != nil {
		m.fail(w, r, "login", "store the session", err)
		return
	}
	m.startCookies(w, r, "login", user.ID, session, token, now, sessionEnd(now, now))
}

// startCookies answers a login or a refresh.
func (m *Module) startCookies(w http.ResponseWriter, r *http.Request, operation string,
	userID, session pgtype.UUID, refresh string, now, end time.Time,
) {
	access, err := m.newAccessToken(userID, session, now)
	if err != nil {
		m.fail(w, r, operation, "sign the access token", err)
		return
	}
	setSessionCookies(w, access, refresh, end.Sub(now))
	w.WriteHeader(http.StatusNoContent)
}

// rotation is a refresh that was granted.
type rotation struct {
	userID, sessionID pgtype.UUID
	token             string
	end               time.Time
}

// errSessionEnded is a refresh token that no session can be refreshed with.
var errSessionEnded = errors.New("there is no session to refresh")

// RefreshSession replaces the refresh token and issues a new access token.
func (m *Module) RefreshSession(w http.ResponseWriter, r *http.Request) {
	now := m.clock()
	granted, err := m.rotate(r.Context(), cookieValue(r, refreshCookie), now)
	switch {
	case errors.Is(err, errSessionEnded):
		writeProblem(w, http.StatusUnauthorized, problem.ProblemCodeSessionEnded, nil)
	case err != nil:
		m.fail(w, r, "refresh", "rotate the token", err)
	default:
		m.startCookies(w, r, "refresh", granted.userID, granted.sessionID, granted.token, now, granted.end)
	}
}

// rotate marks token as used and creates the next one of its session, in one
// transaction that holds the session, so that concurrent refreshes, on any
// instance, take turns. A token used longer than reuseTolerance ago revokes the
// session, which is committed before rotate returns errSessionEnded.
//
// A client that leaves does not stop a revocation: the session must end all the
// same. It does stop a rotation, which would use up a token whose successor
// nobody receives. So the transaction starts and reads without the client's
// cancellation, within the time limits of the pool, and only a rotation heeds it.
func (m *Module) rotate(ctx context.Context, token string, now time.Time) (rotation, error) {
	if token == "" {
		return rotation{}, errSessionEnded
	}
	hash := hashToken(token)

	detached := context.WithoutCancel(ctx)
	// Each statement must see what was committed before it started.
	tx, err := m.pool.BeginTx(detached, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return rotation{}, fmt.Errorf("begin: %w", err)
	}
	// Does nothing after a commit.
	defer func() { _ = tx.Rollback(detached) }()
	queries := m.queries.WithTx(tx)

	session, err := queries.LockSessionOfToken(detached, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return rotation{}, errSessionEnded
	}
	if err != nil {
		return rotation{}, err
	}
	if session.RevokedAt != nil || !now.Before(sessionEnd(session.CreatedAt, session.LastUsedAt)) {
		return rotation{}, errSessionEnded
	}

	usedAt, err := queries.GetRefreshTokenUse(detached, hash)
	if err != nil {
		return rotation{}, err
	}
	if usedAt != nil && now.Sub(*usedAt) > reuseTolerance {
		if err := queries.RevokeSession(detached, db.RevokeSessionParams{Now: now, ID: session.ID}); err != nil {
			return rotation{}, err
		}
		if err := tx.Commit(detached); err != nil {
			return rotation{}, err
		}
		m.logger.WarnContext(detached, "session revoked", "reason", "a used refresh token was presented again")
		return rotation{}, errSessionEnded
	}

	if err := ctx.Err(); err != nil {
		return rotation{}, err
	}
	if err := queries.MarkRefreshTokenUsed(ctx, db.MarkRefreshTokenUsedParams{Now: now, Hash: hash}); err != nil {
		return rotation{}, err
	}
	next, nextHash := newRefreshToken()
	if err := queries.AddRefreshToken(ctx, db.AddRefreshTokenParams{Hash: nextHash, SessionID: session.ID}); err != nil {
		return rotation{}, err
	}
	if err := queries.TouchSession(ctx, db.TouchSessionParams{Now: now, ID: session.ID}); err != nil {
		return rotation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return rotation{}, err
	}
	lastUsed := session.LastUsedAt
	if now.After(lastUsed) {
		lastUsed = now
	}
	return rotation{session.UserID, session.ID, next, sessionEnd(session.CreatedAt, lastUsed)}, nil
}

// LogOut revokes the session of the refresh token and clears both cookies
// (AC-AUT-08). A used token ends its session too, since whoever holds one could
// end it by refreshing with it later. Without a known token there is nothing to
// revoke. A failure keeps the cookies, so that logging out can be tried again.
// The revocation goes on if the client leaves, as when a tab is closed.
func (m *Module) LogOut(w http.ResponseWriter, r *http.Request) {
	if token := cookieValue(r, refreshCookie); token != "" {
		err := m.queries.RevokeSessionOfToken(context.WithoutCancel(r.Context()),
			db.RevokeSessionOfTokenParams{Now: m.clock(), Hash: hashToken(token)})
		if err != nil {
			m.fail(w, r, "logout", "revoke the session", err)
			return
		}
	}
	clearSessionCookies(w)
	w.WriteHeader(http.StatusNoContent)
}

// ChangeName changes the first and last name of the account of the access
// token, without the password, and answers with the account as saved
// (AC-AUT-17). Nothing happens to the sessions.
func (m *Module) ChangeName(w http.ResponseWriter, r *http.Request) {
	m.RequireAccount(http.HandlerFunc(m.changeName)).ServeHTTP(w, r)
}

func (m *Module) changeName(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FirstName *string `json:"firstName"`
		LastName  *string `json:"lastName"`
	}
	if !decode(w, r, &body) {
		return
	}
	var fields []problem.FieldError
	first := checkName("firstName", body.FirstName, &fields)
	last := checkName("lastName", body.LastName, &fields)
	if len(fields) > 0 {
		writeValidationFailed(w, fields)
		return
	}
	id, _ := AccountID(r.Context())
	user, err := m.queries.ChangeName(r.Context(), db.ChangeNameParams{FirstName: first, LastName: last, ID: id})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeUnauthenticated(w)
	case err != nil:
		m.fail(w, r, "name change", "store the name", err)
	default:
		writeAccountBody(w, accountBody{user.FirstName, user.LastName, user.Email, user.VerifiedAt != nil})
	}
}

// GetAccount answers with the account of the access token (AC-AUT-15).
func (m *Module) GetAccount(w http.ResponseWriter, r *http.Request) {
	m.RequireAccount(http.HandlerFunc(m.writeAccount)).ServeHTTP(w, r)
}

func (m *Module) writeAccount(w http.ResponseWriter, r *http.Request) {
	id, _ := AccountID(r.Context())
	user, err := m.queries.GetAccount(r.Context(), id)
	switch {
	// Accounts are never deleted, but a token of one that is not there names
	// no one.
	case errors.Is(err, pgx.ErrNoRows):
		writeUnauthenticated(w)
	case err != nil:
		m.fail(w, r, "account", "read the account", err)
	default:
		writeAccountBody(w, accountBody{user.FirstName, user.LastName, user.Email, user.VerifiedAt != nil})
	}
}
