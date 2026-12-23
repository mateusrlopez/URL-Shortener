package config

import (
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// namesTarget reports whether connString is a PostgreSQL URL that itself names
// a host, a user and a database. pgx would otherwise take what is missing from
// PG* variables or from its own defaults, and the mistake would only show at
// the first query. A password is not required. The keyword/value form of a
// connection string is not accepted.
//
// The three parts are read with net/url, and pgx is required to have understood
// the same ones. A list of hosts is refused: net/url and pgx do not read it
// alike. The errors of both are dropped: they may quote the URL.
func namesTarget(connString string) bool {
	if !strings.HasPrefix(connString, "postgres://") && !strings.HasPrefix(connString, "postgresql://") {
		return false
	}
	parsed, err := pgxpool.ParseConfig(connString)
	if err != nil {
		return false
	}
	u, err := url.Parse(connString)
	if err != nil {
		return false
	}
	query := u.Query()
	// A query parameter replaces what comes before it, as in pgx.
	part := func(value string, keys ...string) string {
		for _, key := range keys {
			if query.Has(key) {
				value = query.Get(key)
			}
		}
		return value
	}
	var user string
	if u.User != nil {
		user = u.User.Username()
	}
	host := part(u.Hostname(), "host")
	user = part(user, "user")
	database := part(strings.TrimPrefix(u.Path, "/"), "dbname", "database")

	conn := parsed.ConnConfig
	return host != "" && user != "" && database != "" &&
		host == conn.Host && user == conn.User && database == conn.Database
}
