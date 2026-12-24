package main

import (
	"bytes"
	"net"
	"net/http"
	"runtime"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// waitPartitions waits for the partitions from today to 7 days ahead, which
// are 8.
func waitPartitions(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	var n int
	// Longer than the longest pause between two attempts.
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		err := pool.QueryRow(t.Context(),
			"SELECT count(*) FROM pg_inherits WHERE inhparent = 'access_events'::regclass").Scan(&n)
		if err == nil && n >= 8 {
			// A run across midnight adds one.
			return
		}
	}
	t.Fatalf("%d partitions, want 8", n)
}

// AC-OPS-09 (partial): two instances that start at once create each partition
// once.
func TestTwoInstancesStartingCreateThePartitions(t *testing.T) {
	db := testkit.Postgres(t)
	first := startWith(t, testDatabase(db.DSN), waitLimit, nil)
	second := startWith(t, testDatabase(db.DSN), waitLimit, nil)

	waitPartitions(t, db.Pool)

	for _, s := range []*running{first, second} {
		s.stop()
		if err := receive(t, s.done); err != nil {
			t.Errorf("serve = %v, want nil", err)
		}
	}
}

// An instance that starts without the database is ready, and creates the
// partitions once the database is back.
func TestCreatesThePartitionsWhenTheDatabaseReturns(t *testing.T) {
	db := testkit.DedicatedPostgres(t)
	db.Stop(t)
	s := startWith(t, testDatabase(db.DSN), waitLimit, nil)
	if code, _ := get(t, s.client, s.publicURL+"/readyz"); code != http.StatusOK {
		t.Errorf("GET /readyz with the database down = %d, want 200", code)
	}

	db.Start(t)

	waitPartitions(t, db.Pool)
}

// A shutdown ends the work on the partitions, without waiting for an attempt
// that the database never answers.
func TestShutdownWhileCreatingThePartitions(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	reached := make(chan net.Conn, 16)
	go func() {
		for {
			conn, err := silent.Accept()
			if err != nil {
				close(reached)
				return
			}
			reached <- conn
		}
	}()
	t.Cleanup(func() {
		_ = silent.Close()
		for conn := range reached {
			_ = conn.Close()
		}
	})
	s := startWith(t, testDatabase("postgres://server@"+silent.Addr().String()+"/server?sslmode=disable"),
		waitLimit, nil)
	conn := receive(t, reached)
	defer func() { _ = conn.Close() }()

	began := time.Now()
	s.stop()

	if err := receive(t, s.done); err != nil {
		t.Errorf("serve = %v, want nil", err)
	}
	stacks := make([]byte, 1<<20)
	if stacks = stacks[:runtime.Stack(stacks, true)]; bytes.Contains(stacks, []byte("CreatePartitionsInBackground")) {
		t.Error("the partitions are still being created after the shutdown")
	}
	// Opening a connection is given up after 5 s by itself.
	if elapsed := time.Since(began); elapsed > 4*time.Second {
		t.Errorf("the shutdown took %s", elapsed)
	}
}
