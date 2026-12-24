package main

import (
	"bytes"
	"net"
	"net/http"
	"runtime"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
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

// AC-EVT-09, AC-EVT-10: a running instance removes a partition that expired, at
// the interval of its settings, and the totals stay.
func TestRemovesExpiredPartitionsAtTheInterval(t *testing.T) {
	db := testkit.Postgres(t)
	startConfig(t, config.Config{
		Database: testDatabase(db.DSN), ShutdownTimeout: waitLimit, PartitionInterval: time.Second,
	}, nil)
	waitPartitions(t, db.Pool)

	// Made after the run at startup, so only a later one can remove it.
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -40)
	name := "access_events_" + day.Format("20060102")
	for _, statement := range []string{
		"CREATE TABLE " + name + " PARTITION OF access_events FOR VALUES FROM ('" +
			day.Format(time.RFC3339) + "') TO ('" + day.AddDate(0, 0, 1).Format(time.RFC3339) + "')",
		"INSERT INTO link_totals (link_id, total, last_visit_at) VALUES (uuidv7(), 3, now())",
	} {
		if _, err := db.Pool.Exec(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	exists := true
	for deadline := time.Now().Add(waitLimit); exists && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err := db.Pool.QueryRow(t.Context(), "SELECT to_regclass($1) IS NOT NULL", name).Scan(&exists); err != nil {
			t.Fatal(err)
		}
	}
	if exists {
		t.Fatalf("%s is still there", name)
	}
	var total int
	if err := db.Pool.QueryRow(t.Context(), "SELECT sum(total) FROM link_totals").Scan(&total); err != nil || total != 3 {
		t.Errorf("totals = %d, %v; want 3", total, err)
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
	// The routine says that it is over as its last step, so its goroutine may
	// still be there for an instant.
	working := func() bool {
		stacks := make([]byte, 1<<20)
		return bytes.Contains(stacks[:runtime.Stack(stacks, true)], []byte("internal/metrics/retention."))
	}
	for deadline := time.Now().Add(time.Second); working(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Error("the partitions are still being created after the shutdown")
			break
		}
	}
	// Opening a connection is given up after 5 s by itself.
	if elapsed := time.Since(began); elapsed > 4*time.Second {
		t.Errorf("the shutdown took %s", elapsed)
	}
}
