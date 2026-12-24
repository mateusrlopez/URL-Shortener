package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// downDatabase is a database that nothing listens for. A pool only connects
// when a query needs it, so most tests never notice.
const downDatabase = "postgres://server:Zq9recognizable7Pw@127.0.0.1:1/server?sslmode=disable"

func testDatabase(url string) config.Database {
	return config.Database{
		URL:        config.NewSecret(url),
		Redirect:   config.Pool{MaxConns: 2, Timeout: time.Second},
		Management: config.Pool{MaxConns: 2, Timeout: waitLimit},

		Events: config.Pool{MaxConns: 2, Timeout: waitLimit},
	}
}

// queryBoth answers 200 when both pools reach the database.
func queryBoth(a *app) {
	a.mux.HandleFunc("GET /query", func(w http.ResponseWriter, r *http.Request) {
		for _, pool := range []interface {
			Ping(context.Context) error
		}{a.redirectDB, a.managementDB} {
			if err := pool.Ping(r.Context()); err != nil {
				http.Error(w, "database unavailable", http.StatusServiceUnavailable)
				return
			}
		}
		_, _ = io.WriteString(w, "queried")
	})
}

// An instance starts and stays up without the database, and uses it once it
// returns, without a restart.
func TestStartsWithTheDatabaseDown(t *testing.T) {
	db := testkit.DedicatedPostgres(t)
	db.Stop(t)
	s := startWith(t, testDatabase(db.DSN), waitLimit, queryBoth)

	for _, path := range []string{"/healthz", "/readyz"} {
		if code, _ := get(t, s.client, s.publicURL+path); code != http.StatusOK {
			t.Errorf("GET %s with the database down = %d, want 200", path, code)
		}
	}
	if code, _ := get(t, s.client, s.publicURL+"/query"); code != http.StatusServiceUnavailable {
		t.Errorf("GET /query with the database down = %d, want 503", code)
	}

	db.Start(t)

	if code, body := get(t, s.client, s.publicURL+"/query"); code != http.StatusOK {
		t.Errorf("GET /query with the database back = %d %q, want 200", code, body)
	}
	if code, _ := get(t, s.client, s.publicURL+"/readyz"); code != http.StatusOK {
		t.Errorf("GET /readyz = %d, want 200", code)
	}
}

// AC-OPS-07: a request that is running a query finishes before the pools close.
func TestShutdownWithAQueryRunning(t *testing.T) {
	db := testkit.Postgres(t)
	s := startWith(t, testDatabase(db.DSN), waitLimit, func(a *app) {
		a.mux.HandleFunc("GET /slow", func(w http.ResponseWriter, r *http.Request) {
			for range 2 {
				// The second query needs a pool that is still open.
				if _, err := a.managementDB.Exec(r.Context(), "SELECT pg_sleep(1)"); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
			}
			_, _ = io.WriteString(w, "finished")
		})
	})

	response := make(chan int, 1)
	go func() {
		resp, err := s.client.Get(s.publicURL + "/slow")
		if err != nil {
			response <- 0
			return
		}
		_ = resp.Body.Close()
		response <- resp.StatusCode
	}()
	for deadline := time.Now().Add(waitLimit); ; time.Sleep(10 * time.Millisecond) {
		var n int
		err := db.Pool.QueryRow(t.Context(),
			"SELECT count(*) FROM pg_stat_activity WHERE state = 'active' AND query = 'SELECT pg_sleep(1)' AND datname = current_database()").Scan(&n)
		if err != nil {
			t.Fatalf("read pg_stat_activity: %v", err)
		}
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the query did not start")
		}
	}

	s.stop()

	if code := receive(t, response); code != http.StatusOK {
		t.Errorf("in-flight request = %d, want 200", code)
	}
	if err := receive(t, s.done); err != nil {
		t.Errorf("serve = %v, want nil", err)
	}
	if err := s.app.managementDB.Ping(t.Context()); err == nil {
		t.Error("the pool is open after the shutdown")
	}
}

// AC-OPS-07: a connection that is never released does not hang the shutdown.
func TestShutdownWithAStuckConnection(t *testing.T) {
	db := testkit.Postgres(t)
	s := startWith(t, testDatabase(db.DSN), 500*time.Millisecond, nil)
	conn, err := s.app.redirectDB.Acquire(t.Context())
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	// Runs before the cleanup of the instance, and lets the pool finish closing.
	defer conn.Release()

	s.stop()

	err = receive(t, s.done)
	if err == nil || !strings.Contains(err.Error(), "database connections still in use") {
		t.Errorf("serve = %v, want the connection still in use", err)
	}
}

// Every pool of an instance is on the internal port, with the database down,
// and stays there while the instance shuts down.
func TestPoolMetricsAreExposed(t *testing.T) {
	// A size for each pool, so that a label on the wrong pool is noticed.
	database := testDatabase(downDatabase)
	database.Management.MaxConns = 3
	database.Events.MaxConns = 4
	s := startWith(t, database, waitLimit, nil)
	code, body := get(t, s.client, s.metricURL+"/metrics")
	if code != http.StatusOK {
		t.Fatalf("GET /metrics = %d", code)
	}
	for _, sample := range []string{
		`db_pool_max_connections{pool="redirect"} 2`,
		`db_pool_max_connections{pool="management"} 3`,
		`db_pool_acquires_total{pool="redirect"} 0`,
		`db_pool_max_connections{pool="events"} 4`,
	} {
		if !strings.Contains(body, sample+"\n") {
			t.Errorf("/metrics misses %s", sample)
		}
	}
	if code, body := get(t, s.client, s.publicURL+"/metrics"); code != http.StatusNotFound || strings.Contains(body, "db_pool_") {
		t.Errorf("GET /metrics on the public port = %d, want 404 without metrics", code)
	}
}
