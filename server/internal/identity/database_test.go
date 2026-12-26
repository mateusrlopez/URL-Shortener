package identity

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	_ "github.com/jackc/pgx/v5/stdlib" // the "pgx" driver for database/sql
	"github.com/pressly/goose/v3"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// AC-AUT-13: with PostgreSQL down every operation answers with an error of the
// contract, and works again without a restart. Nothing secret is logged on the
// way, in success or in failure.
func TestDatabaseDownAndNoSecretsInTheLog(t *testing.T) {
	const email = "recognizable-person@example.com"
	db := testkit.DedicatedPostgres(t)
	in := newInstanceOn(t, db.DSN, newSMTPServer(t, nil))

	wantStatus(t, in.signUp(t, email, password), http.StatusAccepted)
	token := in.smtp.nextToken(t, email)

	// Every flow of a session, those that succeed and those that are refused.
	first := sessionOf(t, in.logIn(t, email, password))
	wantStatus(t, in.account(t, first.access), http.StatusOK)
	second := sessionOf(t, in.refresh(t, first.refresh))
	in.clock.Set(issued.Add(time.Minute))
	wantStatus(t, in.refresh(t, first.refresh), http.StatusUnauthorized)
	wantStatus(t, in.refresh(t, second.refresh), http.StatusUnauthorized)
	wantStatus(t, in.logIn(t, email, password+"?"), http.StatusUnauthorized)
	wantStatus(t, in.logIn(t, "unknown-person@example.com", password), http.StatusUnauthorized)
	wantStatus(t, in.send(t, http.MethodPost, loginPath, `{"password":"`+password), http.StatusBadRequest)
	wantStatus(t, in.do(t, http.MethodPost, refreshPath, "",
		map[string]string{"Origin": "http://evil.example"}, second.refresh), http.StatusForbidden)
	forged := &http.Cookie{Name: accessCookie, Value: first.access.Value + "x"}
	wantStatus(t, in.account(t, forged), http.StatusUnauthorized)
	wantStatus(t, in.logOut(t, second.refresh), http.StatusNoContent)
	in.clock.Set(issued)
	third := sessionOf(t, in.logIn(t, email, password))

	db.Stop(t)
	down := map[string]response{
		"login":   in.logIn(t, email, password),
		"refresh": in.refresh(t, third.refresh),
		"logout":  in.logOut(t, third.refresh),
		"account": in.account(t, third.access),
		"sign-up": in.signUp(t, email, password),
		"resend":  in.resend(t, email),
		"verify":  in.verify(t, token),

		"recovery": in.requestRecovery(t, email),
		"reset":    in.reset(t, token, newPassword),
		"change":   in.change(t, third.access, password, newPassword),
	}
	for name, got := range down {
		t.Run(name, func(t *testing.T) {
			wantProblem(t, got, http.StatusInternalServerError, problem.ProblemCodeInternalError)
			// A logout that failed keeps the cookies, to be tried again.
			if cookies := got.header.Values("Set-Cookie"); len(cookies) != 0 {
				t.Errorf("Set-Cookie = %q", cookies)
			}
		})
	}
	// Not "not verified": the caller cannot know.
	if _, err := in.module.EmailVerified(t.Context(), pgtype.UUID{Valid: true}); err == nil {
		t.Error("EmailVerified with the database down returned no error")
	}
	// The answer does not depend on the account either.
	if got := in.resend(t, "unknown@example.com"); visible(got) != visible(down["resend"]) {
		t.Errorf("resend differs with the database down:\n%s", visible(got))
	}
	db.Start(t)
	// Right after a restart, the pool may still drop old connections.
	for range 20 {
		if in.resend(t, "unknown@example.com").status == http.StatusAccepted {
			break
		}
	}

	// The session that was there is still good.
	sessionOf(t, in.refresh(t, third.refresh))

	wantStatus(t, in.verify(t, token), http.StatusNoContent)
	wantProblem(t, in.verify(t, token), http.StatusUnprocessableEntity, problem.ProblemCodeInvalidToken)
	wantStatus(t, in.signUp(t, email, password), http.StatusAccepted)
	in.smtp.next(t)
	wantProblem(t, in.signUp(t, email, "short-secret"[:11]), http.StatusUnprocessableEntity,
		problem.ProblemCodeValidationFailed,
		problem.FieldError{Field: "password", Code: problem.FieldErrorCodeTooShort})
	wantStatus(t, in.send(t, http.MethodPost, signUpPath, `{"password":"`+password), http.StatusBadRequest)
	in.module.Close(t.Context())

	logs := in.logs.String()
	for _, want := range []string{`"msg":"sign-up failed"`, `"msg":"resend failed"`, `"msg":"email verification failed"`, `"msg":"email sent"`,
		`"msg":"login failed"`, `"msg":"refresh failed"`, `"msg":"logout failed"`, `"msg":"account failed"`,
		`"msg":"session revoked"`,
		`"msg":"password recovery failed"`, `"msg":"password reset failed"`, `"msg":"password change failed"`} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %s: %s", want, logs)
		}
	}
	noSecrets(t, logs, email, token, "short-secre", "unknown-person@example.com", testJWTSecret,
		newPassword, first.access.Value, first.refresh.Value, second.access.Value, second.refresh.Value,
		third.access.Value, third.refresh.Value, accessCookie+"=", refreshCookie+"=")
}

func TestMigrationUpDownAndUp(t *testing.T) {
	db := testkit.Postgres(t)
	conn, err := sql.Open("pgx", db.DSN)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("../../migrations"))
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	tables := func() int {
		var n int
		err := db.Pool.QueryRow(t.Context(),
			"SELECT count(*) FROM pg_tables WHERE tablename IN ('users', 'email_tokens', 'sessions', 'refresh_tokens')").Scan(&n)
		if err != nil {
			t.Fatalf("count the tables: %v", err)
		}
		return n
	}

	// The version before the one of the identity module.
	if _, err := provider.DownTo(t.Context(), 20261223000000); err != nil {
		t.Fatalf("down: %v", err)
	}
	if n := tables(); n != 0 {
		t.Errorf("tables after down = %d, want 0", n)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if n := tables(); n != 4 {
		t.Errorf("tables after up = %d, want 4", n)
	}
}

func TestConstraints(t *testing.T) {
	db := testkit.Postgres(t)
	const hash = "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$a2V5"
	const addUser = `INSERT INTO users (email, password_hash, first_name, last_name)
		VALUES ($1, $2, 'Grimhilde', 'Oddvarsson')`
	const addToken = `INSERT INTO email_tokens (hash, user_id, purpose, expires_at, used_at)
		VALUES (decode(repeat($1, 32), 'hex'), (SELECT id FROM users LIMIT 1), $2, now(), $3)`
	exec := func(query string, args ...any) error {
		_, err := db.Pool.Exec(t.Context(), query, args...)
		return err
	}
	accepted := func(query string, args ...any) {
		t.Helper()
		if err := exec(query, args...); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
	refused := func(constraint, query string, args ...any) {
		t.Helper()
		var pg *pgconn.PgError
		if err := exec(query, args...); !errors.As(err, &pg) || pg.ConstraintName != constraint {
			t.Errorf("%q: error = %v, want the constraint %s", args, err, constraint)
		}
	}

	accepted(addUser, "person@example.com", hash)
	refused("users_email_key", addUser, "person@example.com", hash)
	refused("users_email_normalized", addUser, "Other@example.com", hash)
	refused("users_email_normalized", addUser, " other@example.com", hash)
	refused("users_email_length", addUser, "", hash)
	refused("users_email_length", addUser, strings.Repeat("a", 255), hash)
	refused("users_password_hash_argon2id", addUser, "other@example.com", "a plain password")

	accepted(addToken, "01", "verification", nil)
	refused("email_tokens_unused_key", addToken, "02", "verification", nil)
	accepted(addToken, "02", "password_recovery", nil)
	// Used tokens do not count.
	accepted(addToken, "03", "verification", "2026-01-01T00:00:00Z")
	accepted(addToken, "04", "verification", "2026-01-01T00:00:00Z")
	refused("email_tokens_pkey", addToken, "01", "verification", "2026-01-01T00:00:00Z")
	refused("email_tokens_purpose", addToken, "05", "login", nil)
	refused("email_tokens_hash_length", `INSERT INTO email_tokens (hash, user_id, purpose, expires_at)
		SELECT '\x00', id, 'verification', now() FROM users`)
	refused("email_tokens_user_id_fkey", `INSERT INTO email_tokens (hash, user_id, purpose, expires_at)
		VALUES (decode(repeat('06', 32), 'hex'), uuidv7(), 'verification', now())`)

	refused("sessions_user_id_fkey",
		"INSERT INTO sessions (user_id, created_at, last_used_at) VALUES (uuidv7(), now(), now())")
	accepted("INSERT INTO sessions (user_id, created_at, last_used_at) SELECT id, now(), now() FROM users")
	const addRefresh = `INSERT INTO refresh_tokens (hash, session_id)
		SELECT decode(repeat($1, $2), 'hex'), id FROM sessions`
	accepted(addRefresh, "01", 32)
	refused("refresh_tokens_pkey", addRefresh, "01", 32)
	refused("refresh_tokens_hash_length", addRefresh, "02", 31)
	refused("refresh_tokens_session_id_fkey",
		"INSERT INTO refresh_tokens (hash, session_id) VALUES (decode(repeat('03', 32), 'hex'), uuidv7())")

	// The limits of the names, in characters and not in bytes.
	const addNamed = `INSERT INTO users (email, password_hash, first_name, last_name) VALUES ($1, $2, $3, $4)`
	accepted(addNamed, "named@example.com", hash, strings.Repeat("李", 50), "a")
	for _, name := range []string{"", strings.Repeat("a", 51)} {
		refused("users_first_name_length", addNamed, "other@example.com", hash, name, "a")
		refused("users_last_name_length", addNamed, "other@example.com", hash, "a", name)
	}
}
