// Package linkstest puts links in any state into a test database, including the
// states that the links module cannot create yet. Only test files import it.
package linkstest

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Link is a row to insert. Set Key or Alias.
type Link struct {
	// Owner is the UUID of the account. Empty stands for an account of its own.
	Owner         string
	Key           string
	Alias         string
	Destination   string
	ExpiresAt     *time.Time
	DeactivatedAt *time.Time
}

// Insert stores the link. An alias link also takes the claim of its alias,
// which must be in lowercase, over any link that held it, with no cooldown rule.
func Insert(t testing.TB, pool *pgxpool.Pool, link Link) {
	t.Helper()
	if link.Destination == "" {
		link.Destination = "https://example.com/"
	}
	// One statement, so that the link and its claim appear together.
	_, err := pool.Exec(context.Background(), `
		WITH link AS (
			INSERT INTO links (owner_id, key, alias, destination, expires_at, deactivated_at)
			VALUES (coalesce(nullif($6, '')::uuid, uuidv7()), nullif($1, ''), nullif($2, ''), $3, $4, $5)
			RETURNING id, alias
		)
		INSERT INTO alias_claims (alias, link_id)
		SELECT alias, id FROM link WHERE alias IS NOT NULL
		ON CONFLICT (alias) DO UPDATE SET link_id = excluded.link_id`,
		link.Key, link.Alias, link.Destination, link.ExpiresAt, link.DeactivatedAt, link.Owner)
	if err != nil {
		t.Fatalf("linkstest: insert a link: %v", err)
	}
}
