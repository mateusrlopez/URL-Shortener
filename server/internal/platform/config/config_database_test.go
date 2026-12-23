package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// password is recognizable wherever it leaks, also percent-encoded or in hex.
const password = "Zq9recognizable7Pw"

const databaseURL = "postgres://user:" + password + "@db:5432/name"

const urlRule = "DATABASE_URL is required and must be a PostgreSQL connection string that names a host, user and database"

// setPGVariables gives pgx another source for every part of a connection.
func setPGVariables(t *testing.T) {
	for name, value := range map[string]string{
		"PGHOST": "from-env", "PGUSER": "from-env", "PGDATABASE": "from-env",
		"PGPASSWORD": "from-env", "PGPORT": "5432",
	} {
		t.Setenv(name, value)
	}
}

func TestLoadRequiresHostUserAndDatabase(t *testing.T) {
	tests := []string{
		"postgres://",
		"postgresql://",
		"foo=bar",
		// No host.
		"postgres://user@/name",
		"postgres://user@:5432/name",
		"postgres://user@db/name?host=",
		"user=user dbname=name",
		"host='' user=user dbname=name",
		"user=user dbname=name host=",
		"host=db, user=user dbname=name",
		"user=user dbname=localhost host=''",
		// No user.
		"postgres://db/name",
		"postgres://:password@db/name",
		"postgres://user@db/name?user=",
		"host=db dbname=name",
		"host=db user='' dbname=name",
		// No database.
		"postgres://user@db",
		"postgres://user@db/",
		"postgres://user@db/name?dbname=",
		"host=db user=user",
		"host=db user=user dbname=''",
		// Refused although pgx accepts them: a list of hosts in a URL.
		"postgres://user@one,two/name",
	}
	for _, env := range []string{"without PG variables", "with PG variables"} {
		t.Run(env, func(t *testing.T) {
			if env == "with PG variables" {
				setPGVariables(t)
			}
			for _, value := range tests {
				_, err := Load(func(name string) (string, bool) {
					return value, name == "DATABASE_URL"
				})
				var invalid *Error
				if !errors.As(err, &invalid) {
					t.Errorf("%q: error = %v, want *Error", value, err)
					continue
				}
				if len(invalid.Problems) != 1 || invalid.Problems[0] != urlRule {
					t.Errorf("%q: problems = %q, want only %q", value, invalid.Problems, urlRule)
				}
			}
		})
	}
}

func TestLoadAcceptsDatabaseURL(t *testing.T) {
	tests := []string{
		"postgres://user@db/name",
		"postgresql://user:password@db:5432/name?sslmode=disable",
		"postgres://user:p%40ss%3Aword@[::1]:5432/name",
		"postgres://user@127.0.0.1/name",
		"postgres://user@localhost/name",
		"postgres://user@/name?host=db",
		"postgres://user@/name?host=/var/run/postgresql",
		"postgres:///?host=db&user=user&dbname=name",
		"host=db user=user dbname=name",
		"host=db port=5432 user=user password='a b' database=name sslmode=disable",
		"host = 'db' user = 'user' dbname = 'name'",
		"host=localhost user=user dbname=name",
		"host=/var/run/postgresql user=user dbname=name",
		"host=one,two user=user dbname=name",
	}
	for _, env := range []string{"without PG variables", "with PG variables"} {
		t.Run(env, func(t *testing.T) {
			if env == "with PG variables" {
				setPGVariables(t)
			}
			for _, value := range tests {
				cfg, err := Load(func(name string) (string, bool) {
					return value, name == "DATABASE_URL"
				})
				if err != nil {
					t.Errorf("%q: %v", value, err)
					continue
				}
				if cfg.Database.URL.Reveal() != value {
					t.Errorf("%q: the string is changed", value)
				}
			}
		})
	}
}

func TestLoadDatabaseValues(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"DATABASE_URL":                  databaseURL,
		"DATABASE_REDIRECT_MAX_CONNS":   "3",
		"DATABASE_REDIRECT_TIMEOUT":     "1ms",
		"DATABASE_MANAGEMENT_MAX_CONNS": "7",
		"DATABASE_MANAGEMENT_TIMEOUT":   "24h",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Database{
		URL:        NewSecret(databaseURL),
		Redirect:   Pool{MaxConns: 3, Timeout: time.Millisecond},
		Management: Pool{MaxConns: 7, Timeout: 24 * time.Hour},
	}
	if cfg.Database != want {
		t.Errorf("Database = %+v, want %+v", cfg.Database, want)
	}
	if got := cfg.Database.URL.Reveal(); got != databaseURL {
		t.Error("Reveal does not return the connection string")
	}
}

func TestLoadRejectsDatabaseURL(t *testing.T) {
	tests := map[string]*string{
		"unset": nil,
		"empty": ptr(""),
		"blank": ptr("  "),
		// pgx quotes parts of these in its errors.
		"not a connection string": ptr(password),
		"bad port":                ptr("postgres://user:" + password + "@db:port" + password + "/name"),
		"unescaped password":      ptr("postgres://user:" + password + ":x/y@db/name"),
		"bad option":              ptr("postgres://user:" + password + "@db/name?sslmode=" + password),
		"bad pool option":         ptr("postgres://user:" + password + "@db/name?pool_max_conns=" + password),
		"broken keyword/value":    ptr("host=db password='" + password),
	}
	for name, value := range tests {
		t.Run(name, func(t *testing.T) {
			vars := map[string]string{}
			if value != nil {
				vars["DATABASE_URL"] = *value
			}
			_, err := Load(env(vars))

			var invalid *Error
			if !errors.As(err, &invalid) {
				t.Fatalf("Load error = %v, want *Error", err)
			}
			want := urlRule
			if len(invalid.Problems) != 1 || invalid.Problems[0] != want {
				t.Errorf("problems = %q, want only %q", invalid.Problems, want)
			}
		})
	}
}

func ptr(s string) *string { return &s }

func TestZeroSecretIsEmpty(t *testing.T) {
	if got := (Secret{}).Reveal(); got != "" {
		t.Errorf("Reveal = %q, want empty", got)
	}
}

func TestLoadRejectsPoolSettings(t *testing.T) {
	const value = "s3cr3t-value"
	tests := map[string][]string{
		"_MAX_CONNS": {"", "0", "-1", "1.5", "2147483648", value},
		"_TIMEOUT":   {"", "0", "-1s", "999us", "25h", "500", value},
	}
	for _, prefix := range []string{"DATABASE_REDIRECT", "DATABASE_MANAGEMENT"} {
		for suffix, values := range tests {
			for _, v := range values {
				name := prefix + suffix
				_, err := Load(env(map[string]string{"DATABASE_URL": databaseURL, name: v}))

				var invalid *Error
				if !errors.As(err, &invalid) {
					t.Errorf("%s=%q: error = %v, want *Error", name, v, err)
					continue
				}
				if len(invalid.Problems) != 1 || !strings.HasPrefix(invalid.Problems[0], name+" must be") {
					t.Errorf("%s=%q: problems = %q", name, v, invalid.Problems)
				}
				if strings.Contains(err.Error(), value) {
					t.Errorf("%s: error prints the value: %v", name, err)
				}
			}
		}
	}
}

func TestConfigNeverPrintsThePassword(t *testing.T) {
	cfg, err := Load(env(map[string]string{"DATABASE_URL": databaseURL}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// fmt does not call Format on unexported fields, as app holds its Config.
	type holder struct {
		cfg    Config
		db     Database
		secret Secret
		ptr    *Secret
	}
	held := holder{cfg: cfg, db: cfg.Database, secret: cfg.Database.URL, ptr: &cfg.Database.URL}
	verbs := []string{"%+v", "%#v"}
	for _, letter := range "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		verbs = append(verbs, "%"+string(letter))
	}

	var out bytes.Buffer
	for _, value := range []any{cfg, &cfg, cfg.Database, cfg.Database.URL, held, &held, []holder{held}} {
		for _, verb := range verbs {
			fmt.Fprintf(&out, verb+"\n", value)
		}
		slog.New(slog.NewJSONHandler(&out, nil)).Info("config", "value", value)
		slog.New(slog.NewTextHandler(&out, nil)).Info("config", "value", value)
		if err := json.NewEncoder(&out).Encode(value); err != nil {
			t.Fatalf("encode: %v", err)
		}
	}

	// Lowercase, to find the hex of %x and %X.
	printed := strings.ToLower(out.String())
	for _, leak := range []string{password, fmt.Sprintf("%x", password)} {
		if strings.Contains(printed, strings.ToLower(leak)) {
			t.Fatalf("the password is printed as %q", leak)
		}
	}
	if !strings.Contains(out.String(), redacted) {
		t.Error("no placeholder in the output")
	}
}
