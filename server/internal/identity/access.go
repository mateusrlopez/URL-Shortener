package identity

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

// accessTTL is how long an access token works (AC-AUT-04).
const accessTTL = 15 * time.Minute

// accessClaims are what an access token carries: the account in sub, the
// session in sid, and when it expires.
type accessClaims struct {
	SessionID string `json:"sid"`
	jwt.RegisteredClaims
}

// newAccessToken signs a token of the session, valid from now for accessTTL.
// The expiration has whole seconds, rounded down.
func (m *Module) newAccessToken(userID, sessionID pgtype.UUID, now time.Time) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, accessClaims{
		SessionID: sessionID.String(),
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(accessTTL)),
		},
	}).SignedString([]byte(m.jwtSecret.Reveal()))
}

// accountOf returns the account of an access token. It reads no database, so a
// session that was revoked keeps its token until it expires.
func (m *Module) accountOf(token string) (pgtype.UUID, bool) {
	var claims accessClaims
	_, err := jwt.ParseWithClaims(token, &claims,
		func(*jwt.Token) (any, error) { return []byte(m.jwtSecret.Reveal()), nil },
		// Only this algorithm, whatever the header of the token says.
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(m.clock))
	var account, session pgtype.UUID
	if err != nil || account.Scan(claims.Subject) != nil || session.Scan(claims.SessionID) != nil {
		return pgtype.UUID{}, false
	}
	return account, true
}

type accountKey struct{}

// RequireAccount answers 401 to a request without a valid access token, and
// otherwise runs next, which reads the account with AccountID.
func (m *Module) RequireAccount(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account, ok := m.accountOf(cookieValue(r, accessCookie))
		if !ok {
			writeUnauthenticated(w)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), accountKey{}, account)))
	})
}

// AccountID is the authenticated account of a request that went through
// RequireAccount.
func AccountID(ctx context.Context) (pgtype.UUID, bool) {
	id, ok := ctx.Value(accountKey{}).(pgtype.UUID)
	return id, ok
}

// EmailVerified reports whether the account has a verified email, as the
// database says now. An account that does not exist has none.
func (m *Module) EmailVerified(ctx context.Context, account pgtype.UUID) (bool, error) {
	user, err := m.queries.GetAccount(ctx, account)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && user.VerifiedAt != nil, err
}

func writeUnauthenticated(w http.ResponseWriter) {
	writeProblem(w, http.StatusUnauthorized, problem.ProblemCodeUnauthenticated, nil)
}
