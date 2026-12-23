package testkit

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

func TestPostgresHasTheMigrations(t *testing.T) {
	t.Parallel()
	db := Postgres(t)

	root, err := serverDir()
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(root, "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("migration files = %v, %v", files, err)
	}
	var applied int
	// Version 0 is the row that goose adds when it creates the table.
	query := "SELECT count(*) FROM goose_db_version WHERE is_applied AND version_id > 0"
	if err := db.Pool.QueryRow(context.Background(), query).Scan(&applied); err != nil {
		t.Fatalf("read the version table: %v", err)
	}
	if applied != len(files) {
		t.Errorf("applied migrations = %d, want %d", applied, len(files))
	}
}

func TestPostgresDropsTheDatabase(t *testing.T) {
	t.Parallel()
	observer := Postgres(t)

	var name string
	var leftOpen DB
	t.Run("uses a database", func(t *testing.T) {
		leftOpen = Postgres(t)
		if err := leftOpen.Pool.QueryRow(context.Background(), "SELECT current_database()").Scan(&name); err != nil {
			t.Fatal(err)
		}
	})

	var exists bool
	query := "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)"
	if err := observer.Pool.QueryRow(context.Background(), query, name).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Errorf("database %q is still there after its test", name)
	}
}

func TestBrokenMigrationIsReported(t *testing.T) {
	t.Parallel()
	db := Postgres(t)

	dir := t.TempDir()
	broken := "-- +goose Up\nCREATE TABEL broken (id int);\n"
	if err := os.WriteFile(filepath.Join(dir, "99999999999999_broken.sql"), []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}

	err := applyMigrations(context.Background(), db.DSN, dir)
	if err == nil {
		t.Fatal("a broken migration was applied")
	}
	for _, part := range []string{"apply the migrations", "99999999999999_broken.sql", "TABEL"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not mention %q", err, part)
		}
	}
}

func TestRedisRoles(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name               string
		start              func(testing.TB) Redis
		policy, appendOnly string
	}{
		{"cache", RedisCache, "allkeys-lru", "no"},
		{"state", RedisState, "noeviction", "yes"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			config, err := test.start(t).Client.ConfigGet(context.Background(), "*").Result()
			if err != nil {
				t.Fatal(err)
			}
			if got := config["maxmemory-policy"]; got != test.policy {
				t.Errorf("maxmemory-policy = %q, want %q", got, test.policy)
			}
			if got := config["appendonly"]; got != test.appendOnly {
				t.Errorf("appendonly = %q, want %q", got, test.appendOnly)
			}
		})
	}
}

// The tests below use a role of their own, so that no other test takes the
// server between two of their subtests.
func privateRole() *redisRole {
	return &redisRole{command: cacheRole.command}
}

func TestRedisIsEmptiedBeforeReuse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	role := privateRole()

	var address, script string
	var leftOpen *redis.Conn
	t.Run("leaves data, a script and an open connection", func(t *testing.T) {
		first := role.lend(t) //nolint:contextcheck // a server outlives the test that starts it
		address = first.Addr
		if err := first.Client.Set(ctx, "key", "value", 0).Err(); err != nil {
			t.Fatal(err)
		}
		var err error
		if script, err = first.Client.ScriptLoad(ctx, "return 1").Result(); err != nil {
			t.Fatal(err)
		}
		own := redis.NewClient(&redis.Options{Addr: first.Addr, MaxRetries: -1})
		leftOpen = own.Conn()
		if err := leftOpen.Ping(ctx).Err(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("finds nothing", func(t *testing.T) {
		second := role.lend(t) //nolint:contextcheck // a server outlives the test that starts it
		if second.Addr != address {
			t.Fatalf("got the server %s, want %s again", second.Addr, address)
		}
		if size, err := second.Client.DBSize(ctx).Result(); err != nil || size != 0 {
			t.Errorf("DBSIZE = %d, %v; want 0", size, err)
		}
		if exists, err := second.Client.ScriptExists(ctx, script).Result(); err != nil || exists[0] {
			t.Errorf("SCRIPT EXISTS = %v, %v; want false", exists, err)
		}
		if err := leftOpen.Set(ctx, "key", "late", 0).Err(); err == nil {
			t.Error("a connection of the previous test can still write")
		}
	})
}

func TestRedisWithChangedConfigurationIsNotReused(t *testing.T) {
	t.Parallel()
	role := privateRole()

	var address string
	t.Run("changes the configuration", func(t *testing.T) {
		first := role.lend(t)
		address = first.Addr
		if err := first.Client.ConfigSet(context.Background(), "maxmemory", "64mb").Err(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("gets another server", func(t *testing.T) {
		if second := role.lend(t); second.Addr == address {
			t.Error("the server with a changed configuration was reused")
		}
	})
}

// Docker is looked up once per process, so another one runs without it. An
// unreachable DOCKER_HOST alone is not enough, because testcontainers then
// falls back to the default socket. An unknown provider leaves it with none.
func TestWithoutDockerTestsFail(t *testing.T) {
	t.Parallel()
	const probe = "TESTKIT_PROBE_WITHOUT_DOCKER"
	if os.Getenv(probe) != "" {
		Postgres(t)
		return
	}

	command := exec.Command(os.Args[0], "-test.run=^TestWithoutDockerTestsFail$", "-test.v")
	command.Env = append(os.Environ(), probe+"=1", "DOCKER_HOST=tcp://127.0.0.1:1", "TESTCONTAINERS_PROVIDER=none")
	output, err := command.CombinedOutput()
	if err == nil {
		t.Errorf("the test passed without Docker:\n%s", output)
	}
	if !strings.Contains(string(output), "Docker is not available") || strings.Contains(string(output), "--- SKIP") {
		t.Errorf("want a failure that names Docker, got:\n%s", output)
	}
}

// Production code must not reach the testkit, nor what only it depends on.
func TestServerDoesNotDependOnTheTestkit(t *testing.T) {
	t.Parallel()
	root, err := serverDir()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("go", "list", "-deps", "./cmd/server")
	command.Dir = root
	output, err := command.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, forbidden := range []string{"/platform/testkit", "github.com/pressly/goose", "github.com/testcontainers/", "github.com/moby/"} {
		if strings.Contains(string(output), forbidden) {
			t.Errorf("cmd/server depends on %s", forbidden)
		}
	}
}
