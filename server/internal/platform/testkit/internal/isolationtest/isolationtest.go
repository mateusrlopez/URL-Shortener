// Package isolationtest is the check that tests do not see each other's data.
// Two packages run it, so that go test runs it in two processes at once, and
// both write the same table and key names.
package isolationtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// Run writes under fixed names, from several parallel tests, and expects each
// one to find only what it wrote. owner names the calling package.
func Run(t *testing.T, owner string) {
	t.Helper()
	for i := range 4 {
		value := fmt.Sprintf("%s-%d", owner, i)
		t.Run(value, func(t *testing.T) {
			t.Parallel()
			database(t, testkit.Postgres(t), value)
			server(t, testkit.RedisCache(t), value)
			server(t, testkit.RedisState(t), value)
		})
	}
}

// database creates a table that no migration has. On a shared database, the
// creation itself fails.
func database(t *testing.T, db testkit.DB, value string) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, "CREATE TABLE visits (owner text NOT NULL)"); err != nil {
		t.Fatalf("create the table: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, "INSERT INTO visits VALUES ($1)", value); err != nil {
		t.Fatalf("insert: %v", err)
	}
	var count int
	var first string
	if err := db.Pool.QueryRow(ctx, "SELECT count(*), min(owner) FROM visits").Scan(&count, &first); err != nil {
		t.Fatalf("read: %v", err)
	}
	if count != 1 || first != value {
		t.Errorf("visits has %d rows, the first of %q; want only %q", count, first, value)
	}
}

// server uses keys, a stream, a script and FLUSHALL. On a shared server, the
// key already exists and the stream has other entries.
func server(t *testing.T, r testkit.Redis, value string) {
	t.Helper()
	ctx := context.Background()

	created, err := r.Client.SetNX(ctx, "owner", value, 0).Result()
	if err != nil || !created {
		t.Fatalf("SETNX = %t, %v; want a key that nobody else wrote", created, err)
	}
	if err := r.Client.XAdd(ctx, &redis.XAddArgs{Stream: "events", Values: []string{"owner", value}}).Err(); err != nil {
		t.Fatalf("XADD: %v", err)
	}
	got, err := r.Client.Eval(ctx, "return redis.call('GET', KEYS[1])", []string{"owner"}).Text()
	if err != nil || got != value {
		t.Errorf("script = %q, %v; want %q", got, err, value)
	}
	if length, err := r.Client.XLen(ctx, "events").Result(); err != nil || length != 1 {
		t.Errorf("XLEN = %d, %v; want 1", length, err)
	}
	if err := r.Client.FlushAll(ctx).Err(); err != nil {
		t.Errorf("FLUSHALL: %v", err)
	}
}
