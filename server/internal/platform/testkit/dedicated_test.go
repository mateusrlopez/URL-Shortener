package testkit

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// within runs a call that is expected to answer quickly or not at all.
func within(d time.Duration, call func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return call(ctx)
}

// breakAndRestore checks what Stop, Start, Pause and Resume promise.
func breakAndRestore(t *testing.T, outage *Outage, ping func(context.Context) error) {
	t.Helper()
	address := outage.proxy.address

	outage.Pause()
	if err := within(300*time.Millisecond, ping); !errors.Is(err, context.DeadlineExceeded) {
		var timeout net.Error
		if !errors.As(err, &timeout) || !timeout.Timeout() {
			t.Errorf("paused: ping = %v, want a timeout", err)
		}
	}
	outage.Resume()
	if err := within(stepTimeout, ping); err != nil {
		t.Errorf("resumed: ping = %v", err)
	}

	outage.Stop(t)
	conn, err := net.Dial("tcp", address)
	if err == nil {
		_ = conn.Close()
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("stopped: dial = %v, want connection refused", err)
	}

	outage.Start(t)
	// The first attempt may use a connection that the stop ended.
	if err := within(stepTimeout, func(ctx context.Context) error { return waitReady(ctx, ping) }); err != nil {
		t.Errorf("restarted: ping = %v", err)
	}
}

func TestDedicatedPostgres(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := DedicatedPostgres(t)

	if _, err := db.Pool.Exec(ctx, "CREATE TABLE kept (id int)"); err != nil {
		t.Fatal(err)
	}
	breakAndRestore(t, db.Outage, db.Pool.Ping)

	var tables, migrations int
	query := "SELECT (SELECT count(*) FROM kept), (SELECT count(*) FROM goose_db_version)"
	if err := db.Pool.QueryRow(ctx, query).Scan(&tables, &migrations); err != nil {
		t.Errorf("after the restart: %v", err)
	}
	if migrations == 0 {
		t.Error("no migrations in the dedicated database")
	}
}

func TestDedicatedRedis(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		start func(testing.TB) DedicatedRedis
		kept  int64
	}{
		{"cache", DedicatedRedisCache, 0},
		{"state", DedicatedRedisState, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			r := test.start(t)

			if err := r.Client.Set(ctx, "key", "value", 0).Err(); err != nil {
				t.Fatal(err)
			}
			// go-redis ignores the deadline of a context unless told otherwise.
			impatient := redis.NewClient(&redis.Options{Addr: r.Addr, ContextTimeoutEnabled: true})
			t.Cleanup(func() { _ = impatient.Close() })
			// The append-only file is synced every second, and written before that.
			breakAndRestore(t, r.Outage, func(ctx context.Context) error {
				return impatient.Ping(ctx).Err()
			})

			if count, err := r.Client.Exists(ctx, "key").Result(); err != nil || count != test.kept {
				t.Errorf("keys after the restart = %d, %v; want %d", count, err, test.kept)
			}
		})
	}
}
