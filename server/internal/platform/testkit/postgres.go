package testkit

import (
	"context"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

const (
	// postgresImage is the one of deploy/compose.yaml.
	postgresImage = "postgres:18.7-alpine3.25"
	// templateDatabase holds the migrations and is cloned for every test.
	templateDatabase = "testkit_template"
	// Local test values, not secrets.
	postgresUser     = "testkit"
	postgresPassword = "testkit"
)

// DB is a database of one test, with the migrations applied.
type DB struct {
	// DSN opens more connections, for a test that needs its own pool.
	DSN string
	// Pool has the default settings of pgx.
	Pool *pgxpool.Pool
}

type postgresServer struct {
	container testcontainers.Container
	address   string
	admin     *pgxpool.Pool
}

var (
	sharedPostgres = sync.OnceValues(startSharedPostgres)
	databases      atomic.Uint64
)

// Postgres returns a new database, dropped when the test ends.
func Postgres(t testing.TB) DB {
	t.Helper()
	requireDocker(t)
	server, err := sharedPostgres()
	if err != nil {
		t.Fatalf("testkit: start PostgreSQL: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()

	name := "test_" + strconv.FormatUint(databases.Add(1), 10)
	if _, err := server.admin.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+templateDatabase); err != nil {
		t.Fatalf("testkit: create the database of the test: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
		defer cancel()
		// FORCE also ends the connections of pools the test did not close.
		if _, err := server.admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("testkit: drop the database of the test: %v", err)
		}
	})

	return openDB(t, postgresDSN(server.address, name))
}

func openDB(t testing.TB, dsn string) DB {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("testkit: create the pool: %v", err)
	}
	t.Cleanup(func() { closePool(t, pool) })
	return DB{DSN: dsn, Pool: pool}
}

// closePool reports a connection that was never released, which would
// otherwise block until the timeout of the whole run.
func closePool(t testing.TB, pool *pgxpool.Pool) {
	closed := make(chan struct{})
	go func() {
		pool.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(stepTimeout):
		t.Error("testkit: a connection of db.Pool was never released")
	}
}

func startSharedPostgres() (*postgresServer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	// The data lives in memory: it is thrown away with the container.
	container, address, err := startPostgres(ctx, testcontainers.WithTmpfs(map[string]string{"/var/lib/postgresql": "rw"}))
	if err != nil {
		return nil, err
	}

	if err := migrateTemplate(ctx, address); err != nil {
		return nil, err
	}

	admin, err := pgxpool.New(ctx, postgresDSN(address, "postgres"))
	if err != nil {
		return nil, err
	}
	return &postgresServer{container: container, address: address, admin: admin}, nil
}

// startPostgres returns a server that accepts connections, and its host:port.
func startPostgres(ctx context.Context, opts ...testcontainers.ContainerCustomizer) (testcontainers.Container, string, error) {
	opts = append([]testcontainers.ContainerCustomizer{
		postgres.WithDatabase(templateDatabase),
		postgres.WithUsername(postgresUser),
		postgres.WithPassword(postgresPassword),
		// Durability is off, which is safe only because this data is thrown
		// away: a crash of the machine would corrupt it. The module already
		// sets fsync=off.
		testcontainers.WithCmdArgs(
			"-c", "full_page_writes=off",
			"-c", "synchronous_commit=off",
			// Room for every parallel test to open pools of its own.
			"-c", "max_connections=500",
		),
		publish("5432/tcp", "0"),
	}, opts...)

	var container *postgres.PostgresContainer
	err := recovered(func() (err error) {
		container, err = postgres.Run(ctx, postgresImage, opts...)
		return err
	})
	var reached string
	if err == nil {
		reached, err = address(ctx, container, "5432/tcp")
	}
	if err == nil {
		err = awaitServer(ctx, container, pingPostgres(reached))
	}
	if err != nil {
		// The module returns the container it could not start.
		if container != nil {
			err = abandon(ctx, container, err)
		}
		return nil, "", err
	}
	return container, reached, nil
}

// pingPostgres connects over TCP, which the temporary server of the image's
// initialization does not listen on.
func pingPostgres(address string) func(context.Context) error {
	return func(ctx context.Context) error {
		conn, err := pgx.Connect(ctx, postgresDSN(address, "postgres"))
		if err != nil {
			return err
		}
		return conn.Close(ctx)
	}
}

func postgresDSN(address, database string) string {
	dsn := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(postgresUser, postgresPassword),
		Host:     address,
		Path:     database,
		RawQuery: "sslmode=disable",
	}
	return dsn.String()
}
