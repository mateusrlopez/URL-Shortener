package config

import (
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// placeholder stands for a part that a keyword/value string does not give.
const placeholder = "not-given-by-the-connection-string"

// namesTarget reports whether connString is a PostgreSQL connection string that
// itself names a host, a user and a database. pgx would otherwise take what is
// missing from PG* variables or from its own defaults, and the mistake would
// only show at the first query. A password is not required.
//
// The errors of pgx are dropped: they may quote the connection string.
func namesTarget(connString string) bool {
	parsed, err := pgxpool.ParseConfig(connString)
	if err != nil {
		return false
	}
	if strings.HasPrefix(connString, "postgres://") || strings.HasPrefix(connString, "postgresql://") {
		return urlNamesTarget(connString, parsed)
	}
	return keywordsNameTarget(connString)
}

// urlNamesTarget reads the three parts with net/url, and requires pgx to have
// understood the same ones. A list of hosts is refused: net/url and pgx do not
// read it alike.
func urlNamesTarget(connString string, parsed *pgxpool.Config) bool {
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

// keywordsNameTarget lets pgx do the parsing: a placeholder for each part goes
// before the string, so that only what the string gives replaces it. PG*
// variables cannot: the string takes precedence over them.
func keywordsNameTarget(connString string) bool {
	given := "host=" + placeholder + " user=" + placeholder + " dbname=" + placeholder + " " + connString
	parsed, err := pgxpool.ParseConfig(given)
	if err != nil {
		return false
	}
	conn := parsed.ConnConfig
	if conn.User == placeholder || conn.Database == placeholder || conn.Database == "" {
		return false
	}

	// An empty host, as in host='', is replaced by the default of pgx. That
	// default is also a host that the string may name: it did if, with the name
	// changed wherever the string writes it, no host is the default anymore.
	empty, err := pgxpool.ParseConfig("host=''")
	if err != nil {
		return false
	}
	fallback := empty.ConnConfig.Host
	if hasHost(parsed, fallback) {
		renamed, err := pgxpool.ParseConfig(strings.ReplaceAll(given, fallback, "renamed"))
		if err != nil || hasHost(renamed, fallback) {
			return false
		}
	}
	return !hasHost(parsed, placeholder)
}

// hasHost reports whether host is one of the hosts that pgx would try.
func hasHost(parsed *pgxpool.Config, host string) bool {
	found := parsed.ConnConfig.Host == host
	for _, other := range parsed.ConnConfig.Fallbacks {
		found = found || other.Host == host
	}
	return found
}
