package identity

import (
	"database/sql"
	"encoding/json"
	"io"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"os"
	"reflect"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib" // the "pgx" driver for database/sql
	"github.com/pressly/goose/v3"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// nameCase is a name and what becomes of it: refused with code, or stored as
// stored.
type nameCase struct {
	name, value, stored string
	code                problem.FieldErrorCode
}

func nameCases() []nameCase {
	refused := func(name, value string, code problem.FieldErrorCode) nameCase {
		return nameCase{name: name, value: value, code: code}
	}
	kept := func(name, value string) nameCase { return nameCase{name: name, value: value, stored: value} }
	const format = problem.FieldErrorCodeInvalidFormat
	return []nameCase{
		kept("one character", "a"),
		kept("50 characters", strings.Repeat("a", 50)),
		kept("50 characters of 3 bytes", strings.Repeat("李", 50)),
		refused("51 characters", strings.Repeat("a", 51), problem.FieldErrorCodeTooLong),
		// Each combining accent is a code point of its own.
		kept("50 code points with accents", strings.Repeat("e\u0301", 25)),
		refused("51 code points with accents", strings.Repeat("e\u0301", 25)+"e", problem.FieldErrorCodeTooLong),
		kept("accents", "José"),
		kept("combining accent", "Jose\u0301"),
		kept("two combining marks", "e\u0302\u0301"),
		kept("marks of another script", "प्रिया"),
		kept("another script", "李"),
		kept("straight apostrophe", "D'Ávila"),
		kept("curly apostrophe", "D’Ávila"),
		kept("hyphen and space", "Ana-Maria de Sá"),
		kept("case as typed", "mCDONALD"),
		{name: "spaces at the ends", value: "  Ana  Maria  ", stored: "Ana  Maria"},
		{name: "50 characters between spaces", value: " " + strings.Repeat("a", 50) + " ", stored: strings.Repeat("a", 50)},
		refused("empty", "", problem.FieldErrorCodeRequired),
		refused("only spaces", "   ", problem.FieldErrorCodeRequired),
		refused("only hyphens", "---", problem.FieldErrorCodeNoLetter),
		refused("only apostrophes", "'’", problem.FieldErrorCodeNoLetter),
		refused("a point", "Ana M.", format),
		refused("a digit", "Ana2", format),
		refused("only digits", "123", format),
		refused("an emoji", "Ana 🙂", format),
		refused("an underscore", "Ana_Maria", format),
		refused("another apostrophe", "D‘Avila", format),
		refused("a tab", "Ana\tMaria", format),
		refused("a line break", "Ana\nMaria", format),
		refused("a line break at the end", "Ana\n", format),
		refused("a no-break space", "Ana\u00a0Maria", format),
		refused("a NUL", "Ana\x00", format),
		refused("a right-to-left override", "Ana\u202eairaM", format),
		refused("a left-to-right mark", "Ana\u200e", format),
		refused("an isolate", "\u2067Ana", format),
		refused("a zero width joiner", "An\u200da", format),
		refused("an accent without a letter", "\u0301Ana", format),
		refused("an accent after a space", "Ana \u0301", format),
		// The checks in order: the length, then the characters, then the letter.
		refused("too long and refused characters", strings.Repeat("1", 51), problem.FieldErrorCodeTooLong),
		refused("refused characters and no letter", "-1-", format),
	}
}

// AC-AUT-01, AC-AUT-16: the rules of a name at sign-up, for each of the two.
func TestNameAtSignUp(t *testing.T) {
	in := newInstance(t, nil)
	n := 0
	for _, field := range []string{"firstName", "lastName"} {
		for _, c := range nameCases() {
			t.Run(field+" "+c.name, func(t *testing.T) {
				n++
				email := "person" + strings.Repeat("x", n) + "@example.com"
				body := map[string]any{"firstName": "Ana", "lastName": "Lima", "email": email, "password": password}
				body[field] = c.value
				got := in.send(t, http.MethodPost, signUpPath, jsonBody(t, body))
				if c.code != "" {
					wantProblem(t, got, http.StatusUnprocessableEntity, problem.ProblemCodeValidationFailed,
						problem.FieldError{Field: field, Code: c.code})
					if in.count(t, "SELECT count(*) FROM users WHERE email = $1", email) != 0 {
						t.Error("the refused sign-up created an account")
					}
					return
				}
				wantStatus(t, got, http.StatusAccepted)
				column := map[string]string{"firstName": "first_name", "lastName": "last_name"}[field]
				if stored := in.text(t, "SELECT "+column+" FROM users WHERE email = $1", email); stored != c.stored {
					t.Errorf("stored %q, want %q", stored, c.stored)
				}
			})
		}
	}
}

// AC-AUT-16, AC-AUT-17: the change of name follows the same rules, and answers
// with the account as saved.
func TestChangeOfName(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	stored := func() string { return in.text(t, "SELECT first_name || '|' || last_name FROM users") }

	for _, field := range []string{"firstName", "lastName"} {
		for _, c := range nameCases() {
			t.Run(field+" "+c.name, func(t *testing.T) {
				names := map[string]string{"firstName": "Ana", "lastName": "Lima"}
				names[field] = c.value
				before := stored()
				got := in.changeName(t, s.access, names["firstName"], names["lastName"])
				if c.code != "" {
					wantProblem(t, got, http.StatusUnprocessableEntity, problem.ProblemCodeValidationFailed,
						problem.FieldError{Field: field, Code: c.code})
					if after := stored(); after != before {
						t.Errorf("a refused change stored %q", after)
					}
					return
				}
				names[field] = c.stored
				wantStatus(t, got, http.StatusOK)
				want := jsonBody(t, map[string]any{"firstName": names["firstName"], "lastName": names["lastName"],
					"email": person, "emailVerified": false})
				if !sameJSON(t, got.body, want) {
					t.Errorf("body = %s, want %s", got.body, want)
				}
				if after := stored(); after != names["firstName"]+"|"+names["lastName"] {
					t.Errorf("stored %q", after)
				}
				if read := in.account(t, s.access); read.body != got.body {
					t.Errorf("GET /account = %s, want %s", read.body, got.body)
				}
			})
		}
	}

	t.Run("without names", func(t *testing.T) {
		wantProblem(t, in.do(t, http.MethodPut, namePath, `{}`, map[string]string{"Content-Type": "application/json"}, s.access),
			http.StatusUnprocessableEntity, problem.ProblemCodeValidationFailed,
			problem.FieldError{Field: "firstName", Code: problem.FieldErrorCodeRequired},
			problem.FieldError{Field: "lastName", Code: problem.FieldErrorCodeRequired})
	})
	t.Run("malformed", func(t *testing.T) {
		for _, body := range []string{"", "{", `{"firstName":1}`, "null"} {
			wantProblem(t, in.do(t, http.MethodPut, namePath, body, map[string]string{"Content-Type": "application/json"}, s.access),
				http.StatusBadRequest, problem.ProblemCodeInvalidRequest)
		}
	})
	t.Run("without a session", func(t *testing.T) {
		before := stored()
		wantProblem(t, in.changeName(t, &http.Cookie{Name: accessCookie, Value: "x"}, "Bo", "Ek"),
			http.StatusUnauthorized, problem.ProblemCodeUnauthenticated)
		// A token of an account that does not exist.
		wantProblem(t, in.changeName(t, in.accessCookieOf(t), "Bo", "Ek"),
			http.StatusUnauthorized, problem.ProblemCodeUnauthenticated)
		if after := stored(); after != before {
			t.Errorf("stored %q without a session", after)
		}
	})
}

func sameJSON(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y map[string]any
	decodeJSON(t, a, &x)
	decodeJSON(t, b, &y)
	return reflect.DeepEqual(x, y)
}

func decodeJSON(t *testing.T, body string, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), into); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
}

// AC-AUT-17: the change needs no password, and every session goes on.
func TestChangeOfNameKeepsTheSessions(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	here := sessionOf(t, in.logIn(t, person, password))
	there := sessionOf(t, in.logIn(t, person, password))

	got := in.changeName(t, here.access, "Ana", "Lima")
	wantStatus(t, got, http.StatusOK)
	wantNoCookies(t, got)
	if n := in.count(t, "SELECT count(*) FROM sessions WHERE revoked_at IS NULL"); n != 2 {
		t.Errorf("live sessions = %d, want 2", n)
	}
	sessionOf(t, in.refresh(t, here.refresh))
	sessionOf(t, in.refresh(t, there.refresh))
	wantStatus(t, in.logIn(t, person, password), http.StatusNoContent)
}

// AC-AUT-03, AC-AUT-18: signing up again changes neither the password nor the
// name, and the email greets the stored name, verified or not.
func TestSignUpAgainKeepsTheName(t *testing.T) {
	in := newInstance(t, nil)
	stored := func() string {
		return in.text(t, "SELECT first_name || '|' || last_name || '|' || password_hash FROM users")
	}
	created := in.signUpAs(t, "Mariana", "Costa", person, password)
	wantStatus(t, created, http.StatusAccepted)
	wantGreeting(t, in.smtp.next(t), "Mariana")
	before := stored()

	again := in.signUpAs(t, "Intruder", "Person", person, "another fictitious password")
	second := in.smtp.next(t)
	wantGreeting(t, second, "Mariana")
	if after := stored(); after != before {
		t.Errorf("unverified: %q became %q", before, after)
	}
	wantStatus(t, in.verify(t, tokenOf(t, second)), http.StatusNoContent)

	verified := in.signUpAs(t, "Intruder", "Person", person, "another fictitious password")
	notice := in.smtp.next(t)
	wantGreeting(t, notice, "Mariana")
	if strings.Contains(notice.data, "Intruder") {
		t.Errorf("the notice has the typed name: %q", notice.data)
	}
	if after := stored(); after != before {
		t.Errorf("verified: %q became %q", before, after)
	}
	for _, got := range []response{again, verified} {
		if visible(got) != visible(created) {
			t.Errorf("answers differ:\n%s\n%s", visible(created), visible(got))
		}
	}
}

// bodyOf is the text of a message, as a mail program shows it.
func bodyOf(t testing.TB, got received) (mail.Header, string) {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(got.data))
	if err != nil {
		t.Fatalf("parse the message: %v", err)
	}
	reader := msg.Body
	switch encoding := msg.Header.Get("Content-Transfer-Encoding"); encoding {
	case "":
	case "quoted-printable":
		reader = quotedprintable.NewReader(msg.Body)
	default:
		t.Fatalf("Content-Transfer-Encoding = %q", encoding)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read the body: %v", err)
	}
	// The test server leaves bare line feeds, and quoted-printable writes CRLF.
	return msg.Header, strings.ReplaceAll(string(body), "\r\n", "\n")
}

func wantGreeting(t testing.TB, got received, name string) {
	t.Helper()
	if _, body := bodyOf(t, got); !strings.HasPrefix(body, "Hi "+name+",\n\n") {
		t.Errorf("body = %q, want the greeting of %q", body, name)
	}
}

// AC-AUT-18: the three emails greet the stored first name, in the body only,
// through a server with or without 8BITMIME.
func TestEmailsGreetTheStoredName(t *testing.T) {
	for _, eightBit := range []bool{false, true} {
		for _, name := range []string{"Mariana", "José", "D’Ávila", "李", strings.Repeat("Ω", 50)} {
			t.Run(map[bool]string{false: "7BIT ", true: "8BITMIME "}[eightBit]+name, func(t *testing.T) {
				in := newInstance(t, func(s *smtpServer) { s.eightBit = eightBit })
				check := func(subject string, contains string) {
					t.Helper()
					got := in.smtp.next(t)
					// Nothing outside ASCII goes on the wire, so no server needs
					// an extension to carry it.
					if !isASCII(got.data) {
						t.Errorf("%s has bytes outside ASCII: %q", subject, got.data)
					}
					for line := range strings.SplitSeq(got.data, "\n") {
						if len(line) > 998 {
							t.Errorf("%s has a line of %d bytes", subject, len(line))
						}
					}
					header, body := bodyOf(t, got)
					if header.Get("Subject") != subject {
						t.Errorf("Subject = %q, want %q", header.Get("Subject"), subject)
					}
					for key, values := range header {
						if strings.Contains(strings.Join(values, " "), name) {
							t.Errorf("%s has the name in the header %s", subject, key)
						}
					}
					if !strings.HasPrefix(body, "Hi "+name+",\n\n") || !strings.Contains(body, contains) {
						t.Errorf("%s body = %q", subject, body)
					}
				}
				// The stored name and not a typed one, in every message.
				wantStatus(t, in.signUpAs(t, name, "Costa", person, password), http.StatusAccepted)
				check("Verify your email", appURL+verifyPath)
				wantStatus(t, in.resend(t, person), http.StatusAccepted)
				check("Verify your email", appURL+verifyPath)
				wantStatus(t, in.requestRecovery(t, person), http.StatusAccepted)
				check("Reset your password", appURL+resetPath)
				in.exec(t, "UPDATE users SET verified_at = now()")
				wantStatus(t, in.signUpAs(t, "Typed", "Now", person, password), http.StatusAccepted)
				check("You already have an account", "Nothing was changed.")
			})
		}
	}
}

// AC-AUT-17, AC-AUT-18: after a change, the emails greet the new first name.
func TestEmailGreetsTheChangedName(t *testing.T) {
	in := newInstance(t, nil)
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	wantStatus(t, in.changeName(t, s.access, "Zoë", "Lima"), http.StatusOK)
	wantStatus(t, in.requestRecovery(t, person), http.StatusAccepted)
	wantGreeting(t, in.smtp.next(t), "Zoë")
}

// AC-AUT-16: names never appear in the log, whatever happens to the request.
func TestNoNameInTheLog(t *testing.T) {
	db := testkit.DedicatedPostgres(t)
	in := newInstanceOn(t, db.DSN, newSMTPServer(t, nil))
	in.pool = db.Pool
	in.signedUp(t, person)
	s := sessionOf(t, in.logIn(t, person, password))
	const first, last = "Xanthippe", "Vercingetorix"

	wantStatus(t, in.changeName(t, s.access, first, last), http.StatusOK)
	wantStatus(t, in.changeName(t, s.access, first+"1", last), http.StatusUnprocessableEntity)
	wantStatus(t, in.signUpAs(t, first, last+".", "other@example.com", password), http.StatusUnprocessableEntity)
	// An error of PostgreSQL may quote what was sent to it.
	in.exec(t, "ALTER TABLE users ADD CONSTRAINT refused CHECK (first_name <> '"+first+"') NOT VALID")
	wantStatus(t, in.changeName(t, s.access, first, last), http.StatusInternalServerError)
	wantStatus(t, in.signUpAs(t, first, last, "third@example.com", password), http.StatusInternalServerError)
	db.Stop(t)
	wantStatus(t, in.changeName(t, s.access, first, last), http.StatusInternalServerError)
	wantStatus(t, in.signUpAs(t, first, last, person, password), http.StatusInternalServerError)

	logs := in.logs.String()
	if !strings.Contains(logs, "name change failed") {
		t.Errorf("the failure is not in the log: %s", logs)
	}
	noSecrets(t, logs, first, last)
}

// AC-AUT-18: the accounts that exist get "Unnamed Account", and the migration
// goes down again with them.
func TestNameMigrationOnADatabaseWithAccounts(t *testing.T) {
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
	const before = 20261225400000
	down := func() {
		t.Helper()
		if _, err := provider.DownTo(t.Context(), before); err != nil {
			t.Fatalf("down: %v", err)
		}
	}
	up := func() {
		t.Helper()
		if _, err := provider.Up(t.Context()); err != nil {
			t.Fatalf("up: %v", err)
		}
	}
	exec := func(query string) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	read := func() string {
		t.Helper()
		var got string
		if err := conn.QueryRowContext(t.Context(),
			"SELECT string_agg(email || ' ' || first_name || ' ' || last_name, ', ' ORDER BY email) FROM users").Scan(&got); err != nil {
			t.Fatalf("read: %v", err)
		}
		return got
	}

	down()
	exec(`INSERT INTO users (email, password_hash) VALUES
		('a@example.com', '$argon2id$x'), ('b@example.com', '$argon2id$x')`)
	up()
	const want = "a@example.com Unnamed Account, b@example.com Unnamed Account"
	if got := read(); got != want {
		t.Errorf("after up: %q, want %q", got, want)
	}
	// A new account says its names: there is no default.
	if _, err := conn.ExecContext(t.Context(),
		"INSERT INTO users (email, password_hash) VALUES ('c@example.com', '$argon2id$x')"); err == nil {
		t.Error("an account without names was stored")
	}
	for _, column := range []string{"first_name", "last_name"} {
		if _, err := conn.ExecContext(t.Context(),
			"INSERT INTO users (email, password_hash, "+column+") VALUES ('c@example.com', '$argon2id$x', 'Ana')"); err == nil {
			t.Errorf("an account with only %s was stored", column)
		}
	}
	down()
	up()
	if got := read(); got != want {
		t.Errorf("after down and up: %q, want %q", got, want)
	}
}
