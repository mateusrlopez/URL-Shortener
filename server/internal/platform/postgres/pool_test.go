package postgres_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/postgres"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

const (
	// limit is the time limit of the pools under test.
	limit = 500 * time.Millisecond
	// slow is a statement that runs far beyond it.
	slow = "SELECT pg_sleep(60)"
	// bound is how long a limited step may take before the test calls it
	// unlimited. It leaves room for a loaded machine and stays far below the 60 s
	// of slow.
	bound = 10 * time.Second
)

// pools are the two of an instance, with limits that tell them apart.
var pools = map[string]config.Pool{
	"redirect":   {MaxConns: 1, Timeout: limit},
	"management": {MaxConns: 2, Timeout: 2 * limit},
}

func newPool(t *testing.T, dsn string, cfg config.Pool) *pgxpool.Pool {
	t.Helper()
	pool, err := postgres.NewPool(t.Context(), config.NewSecret(dsn), cfg)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), bound)
		defer cancel()
		if err := postgres.Close(ctx, pool); err != nil {
			t.Errorf("close the pool: %v", err)
		}
	})
	return pool
}

func backend(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var pid int
	if err := pool.QueryRow(t.Context(), "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatalf("query the backend: %v", err)
	}
	return pid
}

// waitNoStatement waits until the server runs no statement like pattern. A
// cancellation reaches the server a moment after the client gave up.
func waitNoStatement(t *testing.T, observer *pgxpool.Pool, pattern string) {
	t.Helper()
	deadline := time.Now().Add(bound)
	for running(t, observer, pattern) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the server is still running %q", pattern)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func running(t *testing.T, observer *pgxpool.Pool, pattern string) int {
	t.Helper()
	var n int
	err := observer.QueryRow(t.Context(),
		`SELECT count(*) FROM pg_stat_activity
		 WHERE datname = current_database() AND state = 'active' AND query LIKE $1 AND pid <> pg_backend_pid()`,
		pattern).Scan(&n)
	if err != nil {
		t.Fatalf("read pg_stat_activity: %v", err)
	}
	return n
}

// within runs call and fails the test if it does not return, so that a missing
// bound fails at once instead of hanging until the timeout of the whole run.
func within(t *testing.T, call func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- call() }()
	select {
	case err := <-done:
		return err
	case <-time.After(bound):
		t.Fatalf("still blocked after %s: nothing bounds it", bound)
		return nil
	}
}

func wantCanceledByServer(t *testing.T, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "57014" || !strings.Contains(pgErr.Message, "statement timeout") {
		t.Errorf("error = %v, want the statement timeout of PostgreSQL", err)
	}
}

func TestPoolSettings(t *testing.T) {
	db := testkit.Postgres(t)
	for name, cfg := range pools {
		t.Run(name, func(t *testing.T) {
			pool := newPool(t, db.DSN, cfg)
			if got := pool.Config().MaxConns; got != cfg.MaxConns {
				t.Errorf("MaxConns = %d, want %d", got, cfg.MaxConns)
			}
			var got string
			if err := pool.QueryRow(t.Context(), "SHOW statement_timeout").Scan(&got); err != nil {
				t.Fatalf("show statement_timeout: %v", err)
			}
			want := map[time.Duration]string{limit: "500ms", 2 * limit: "1s"}[cfg.Timeout]
			if got != want {
				t.Errorf("statement_timeout = %s, want %s", got, want)
			}
		})
	}
}

// Every way of running a statement is canceled by the server, which keeps the
// connection.
func TestStatementsOverTheLimitAreCanceled(t *testing.T) {
	db := testkit.Postgres(t)
	steps := map[string]func(context.Context, *pgxpool.Pool) error{
		"exec": func(ctx context.Context, pool *pgxpool.Pool) error {
			_, err := pool.Exec(ctx, slow)
			return err
		},
		"query": func(ctx context.Context, pool *pgxpool.Pool) error {
			rows, err := pool.Query(ctx, slow)
			if err != nil {
				return err
			}
			rows.Close()
			return rows.Err()
		},
		"query row": func(ctx context.Context, pool *pgxpool.Pool) error {
			return pool.QueryRow(ctx, slow).Scan(nil)
		},
		"batch": func(ctx context.Context, pool *pgxpool.Pool) error {
			batch := &pgx.Batch{}
			batch.Queue(slow)
			return pool.SendBatch(ctx, batch).Close()
		},
		"transaction": func(ctx context.Context, pool *pgxpool.Pool) error {
			return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, slow)
				return err
			})
		},
	}
	for name, cfg := range pools {
		pool := newPool(t, db.DSN, config.Pool{MaxConns: 1, Timeout: cfg.Timeout})
		for step, run := range steps {
			t.Run(name+"/"+step, func(t *testing.T) {
				before := backend(t, pool)
				start := time.Now()
				wantCanceledByServer(t, run(t.Context(), pool))
				if took := time.Since(start); took < cfg.Timeout || took > bound {
					t.Errorf("took %s, want the limit of %s", took, cfg.Timeout)
				}
				if n := running(t, db.Pool, "%pg_sleep%"); n != 0 {
					t.Errorf("%d statements still running on the server", n)
				}
				if after := backend(t, pool); after != before {
					t.Errorf("backend = %d, want the same connection, %d", after, before)
				}
			})
		}
	}
}

func TestCopyOverTheLimitIsCanceled(t *testing.T) {
	db := testkit.Postgres(t)
	_, err := db.Pool.Exec(t.Context(), `
		CREATE TABLE copied (n int);
		CREATE FUNCTION slow_row() RETURNS trigger LANGUAGE plpgsql AS
			$$ BEGIN PERFORM pg_sleep(60); RETURN NEW; END $$;
		CREATE TRIGGER slow_row BEFORE INSERT ON copied FOR EACH ROW EXECUTE FUNCTION slow_row()`)
	if err != nil {
		t.Fatalf("create the table: %v", err)
	}
	pool := newPool(t, db.DSN, pools["redirect"])

	_, err = pool.CopyFrom(t.Context(), pgx.Identifier{"copied"}, []string{"n"}, pgx.CopyFromRows([][]any{{int32(1)}}))

	wantCanceledByServer(t, err)
	waitNoStatement(t, db.Pool, "copy%")
	backend(t, pool)
}

// Without the server's limit, the client still gives up, and the cancellation
// reaches the server.
func TestClientGivesUpWhenTheServerDoesNotCancel(t *testing.T) {
	db := testkit.Postgres(t)
	for name, cfg := range pools {
		t.Run(name, func(t *testing.T) {
			pool := newPool(t, db.DSN, config.Pool{MaxConns: 1, Timeout: cfg.Timeout})
			conn, err := pool.Acquire(t.Context())
			if err != nil {
				t.Fatalf("acquire: %v", err)
			}
			if _, err := conn.Exec(t.Context(), "SET statement_timeout = 0"); err != nil {
				conn.Release()
				t.Fatalf("set: %v", err)
			}

			start := time.Now()
			err = within(t, func() error {
				_, err := conn.Exec(context.Background(), slow)
				return err
			})
			took := time.Since(start)
			conn.Release()

			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("error = %v, want context.DeadlineExceeded", err)
			}
			if took < cfg.Timeout || took > bound {
				t.Errorf("took %s, want about the limit of %s", took, cfg.Timeout)
			}
			waitNoStatement(t, db.Pool, "%pg_sleep%")
			backend(t, pool)
		})
	}
}

func TestSilentServerDoesNotHoldTheCaller(t *testing.T) {
	t.Parallel()
	db := testkit.DedicatedPostgres(t)
	pool := newPool(t, db.DSN, pools["redirect"])
	backend(t, pool)

	db.Pause(t)
	// The first call uses the open connection, the second one opens another.
	for range 2 {
		start := time.Now()
		err := within(t, func() error {
			_, err := pool.Exec(context.Background(), "SELECT 1")
			return err
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error = %v, want context.DeadlineExceeded", err)
		}
		if took := time.Since(start); took > bound {
			t.Errorf("took %s", took)
		}
	}
	db.Resume(t)

	backend(t, pool)
}

// Each step bounds itself on a connection that is already held, with a server
// that stopped answering.
func TestSilentServerDoesNotHoldAConnection(t *testing.T) {
	t.Parallel()
	db := testkit.DedicatedPostgres(t)
	if _, err := db.Pool.Exec(t.Context(), "CREATE TABLE copied (n int)"); err != nil {
		t.Fatalf("create the table: %v", err)
	}
	copyRow := func(ctx context.Context, conn *pgxpool.Conn) error {
		_, err := conn.CopyFrom(ctx, pgx.Identifier{"copied"}, []string{"n"}, pgx.CopyFromRows([][]any{{int32(1)}}))
		return err
	}
	steps := map[string]func(context.Context, *pgxpool.Conn) error{
		"batch": func(ctx context.Context, conn *pgxpool.Conn) error {
			batch := &pgx.Batch{}
			batch.Queue("SELECT 1")
			return conn.SendBatch(ctx, batch).Close()
		},
		"copy": copyRow,
		"prepare": func(ctx context.Context, conn *pgxpool.Conn) error {
			_, err := conn.Conn().Prepare(ctx, "one", "SELECT 1")
			return err
		},
		"begin": func(ctx context.Context, conn *pgxpool.Conn) error {
			_, err := conn.Begin(ctx)
			return err
		},
	}
	pool := newPool(t, db.DSN, config.Pool{MaxConns: int32(len(steps)), Timeout: limit})
	conns := map[string]*pgxpool.Conn{}
	for name := range steps {
		conn, err := pool.Acquire(t.Context())
		if err != nil {
			t.Fatalf("acquire: %v", err)
		}
		defer conn.Release()
		conns[name] = conn
	}
	// A first copy caches the description of the table. Otherwise the copy
	// would stop at asking for it, which has a bound of its own.
	if err := copyRow(t.Context(), conns["copy"]); err != nil {
		t.Fatalf("copy: %v", err)
	}

	db.Pause(t)
	// Deferred last, to run before the connections are released.
	defer db.Resume(t)
	for name, step := range steps {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			// A context with no deadline, as a module that sets none would pass.
			err := within(t, func() error { return step(context.Background(), conns[name]) })
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("error = %v, want context.DeadlineExceeded", err)
			}
			if took := time.Since(start); took < limit {
				t.Errorf("took %s, want at least the limit of %s", took, limit)
			}
		})
	}
}

// PostgreSQL stops the statement timer before it commits, so a slow commit is
// ended by the client.
func TestSlowCommitIsEndedByTheClient(t *testing.T) {
	db := testkit.Postgres(t)
	_, err := db.Pool.Exec(t.Context(), `
		CREATE TABLE committed (n int);
		CREATE FUNCTION slow_commit() RETURNS trigger LANGUAGE plpgsql AS
			$$ BEGIN PERFORM pg_sleep(60); RETURN NULL; END $$;
		CREATE CONSTRAINT TRIGGER slow_commit AFTER INSERT ON committed
			DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION slow_commit()`)
	if err != nil {
		t.Fatalf("create the table: %v", err)
	}
	pool := newPool(t, db.DSN, pools["redirect"])
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), "INSERT INTO committed VALUES (1)"); err != nil {
		t.Fatalf("insert: %v", err)
	}

	err = within(t, func() error { return tx.Commit(context.Background()) })

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Commit = %v, want context.DeadlineExceeded", err)
	}
	waitNoStatement(t, db.Pool, "commit%")
}

func TestConnectTimeout(t *testing.T) {
	for query, want := range map[string]time.Duration{
		"":                   5 * time.Second,
		"?connect_timeout=2": 2 * time.Second,
	} {
		pool := newPool(t, "postgres://user:password@127.0.0.1:1/name"+query, pools["redirect"])
		if got := pool.Config().ConnConfig.ConnectTimeout; got != want {
			t.Errorf("with %q: ConnectTimeout = %s, want %s", query, got, want)
		}
	}
}

// A full pool makes the next caller fail within the limit, and serves again once
// a connection is released.
func TestFullPool(t *testing.T) {
	db := testkit.Postgres(t)
	for name, cfg := range pools {
		t.Run(name, func(t *testing.T) {
			pool := newPool(t, db.DSN, cfg)
			var held []*pgxpool.Conn
			release := func() {
				for _, conn := range held {
					conn.Release()
				}
				held = nil
			}
			defer release()
			for range cfg.MaxConns {
				conn, err := pool.Acquire(t.Context())
				if err != nil {
					t.Fatalf("acquire: %v", err)
				}
				held = append(held, conn)
			}

			// A context with no deadline, as a module that sets none would pass.
			start := time.Now()
			err := within(t, func() error {
				_, err := pool.Exec(context.Background(), "SELECT 1")
				return err
			})
			took := time.Since(start)

			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("error = %v, want context.DeadlineExceeded", err)
			}
			if took < cfg.Timeout || took > bound {
				t.Errorf("took %s, want the limit of %s", took, cfg.Timeout)
			}
			release()
			backend(t, pool)
		})
	}
}

// Neither a refused connection nor a refused password puts the password in the
// error that a module would log.
func TestConnectionErrorsDoNotCarryThePassword(t *testing.T) {
	const password = "Zq9recognizable7Pw"
	db := testkit.Postgres(t)
	server := db.Pool.Config().ConnConfig
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closed := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	for name, address := range map[string]string{
		"refused connection": closed,
		"refused password":   net.JoinHostPort(server.Host, strconv.Itoa(int(server.Port))),
	} {
		t.Run(name, func(t *testing.T) {
			pool := newPool(t, "postgres://testkit:"+password+"@"+address+"/postgres?sslmode=disable", pools["redirect"])

			_, err := pool.Exec(t.Context(), "SELECT 1")
			if err == nil {
				t.Fatal("the query succeeded")
			}
			var out bytes.Buffer
			slog.New(slog.NewJSONHandler(&out, nil)).Error("query failed", "error", err)
			if strings.Contains(out.String(), password) {
				t.Errorf("the log carries the password: %s", &out)
			}
		})
	}
}

// A context that is already done, because requests used up the shutdown timeout,
// does not make idle pools look busy.
func TestCloseIdlePoolsWithADoneContext(t *testing.T) {
	db := testkit.Postgres(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 20 {
		idle := []*pgxpool.Pool{newPool(t, db.DSN, pools["redirect"]), newPool(t, db.DSN, pools["management"])}
		for _, pool := range idle {
			backend(t, pool)
		}

		if err := postgres.Close(ctx, idle...); err != nil {
			t.Fatalf("Close = %v, want nil", err)
		}
		for _, pool := range idle {
			if total := pool.Stat().TotalConns(); total != 0 {
				t.Fatalf("%d connections left after Close", total)
			}
		}
	}
}

func TestCloseGivesUpOnAHeldConnection(t *testing.T) {
	db := testkit.Postgres(t)
	pool, err := postgres.NewPool(t.Context(), config.NewSecret(db.DSN), pools["management"])
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	conn, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	t.Cleanup(pool.Close)
	t.Cleanup(conn.Release)

	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	start := time.Now()
	err = postgres.Close(ctx, pool)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Close = %v, want context.DeadlineExceeded", err)
	}
	if took := time.Since(start); took > bound {
		t.Errorf("took %s", took)
	}
}
