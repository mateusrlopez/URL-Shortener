package testkit

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

// Outage breaks and restores a dedicated server. Its address stays the same,
// so pools and clients recover as they would in the environment.
type Outage struct {
	container testcontainers.Container
	port      string // the port inside the container
	proxy     *proxy
	ping      func(address string) func(context.Context) error
}

// Stop shuts the server down: connections end, and new ones are refused.
func (o *Outage) Stop(t testing.TB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()

	grace := 10 * time.Second
	err := o.container.Stop(ctx, &grace)
	o.proxy.down()
	if err != nil {
		t.Fatalf("testkit: stop the server: %v", err)
	}
}

// Start brings a stopped server back and returns when it accepts connections.
// Only what the server persists is still there.
func (o *Outage) Start(t testing.TB) {
	t.Helper()
	if err := o.start(); err != nil {
		t.Fatalf("testkit: start the server again: %v", err)
	}
}

func (o *Outage) start() error {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	if err := o.container.Start(ctx); err != nil {
		return err
	}
	address, err := o.container.PortEndpoint(ctx, o.port, "")
	if err != nil {
		return err
	}
	if err := waitReady(ctx, o.ping(address)); err != nil {
		return err
	}
	return o.proxy.up(address)
}

// Pause makes the server stop answering: connections stay open and new ones are
// accepted, but nothing gets through until Resume. It happens in the network
// between the test and the server, which itself keeps running: a request that
// had already arrived still completes.
func (o *Outage) Pause() { o.proxy.pause() }

// Resume lets through what a pause held back.
func (o *Outage) Resume() { o.proxy.resume() }

// DedicatedDB is a PostgreSQL server of one test, which may break it.
type DedicatedDB struct {
	DB
	*Outage
}

// DedicatedRedis is a Redis server of one test, which may break it.
type DedicatedRedis struct {
	Redis
	*Outage
}

// DedicatedPostgres starts a server for this test alone, with the migrations
// applied. It takes seconds: use Postgres unless the test breaks the server.
func DedicatedPostgres(t testing.TB) DedicatedDB {
	t.Helper()
	requireDocker(t)
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	container, address, err := startPostgres(ctx)
	removeAfter(t, container)
	if err != nil {
		t.Fatalf("testkit: start PostgreSQL: %v", err)
	}
	if err := migrateTemplate(ctx, address); err != nil {
		t.Fatalf("testkit: %v", err)
	}

	outage := newOutage(t, container, "5432/tcp", address, pingPostgres)
	db := openDB(t, postgresDSN(outage.proxy.address, templateDatabase))
	// Last registered, first run: closing the pool must not wait on a pause.
	t.Cleanup(outage.proxy.down)
	return DedicatedDB{DB: db, Outage: outage}
}

// DedicatedRedisCache is RedisCache for a test that breaks it. A restart loses
// every key.
func DedicatedRedisCache(t testing.TB) DedicatedRedis {
	t.Helper()
	return cacheRole.dedicated(t)
}

// DedicatedRedisState is RedisState for a test that breaks it. A restart keeps
// what the append-only file holds.
func DedicatedRedisState(t testing.TB) DedicatedRedis {
	t.Helper()
	return stateRole.dedicated(t)
}

func (r *redisRole) dedicated(t testing.TB) DedicatedRedis {
	t.Helper()
	requireDocker(t)
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	// No tmpfs: the data has to survive a restart.
	server, err := r.run(ctx)
	if err != nil {
		t.Fatalf("testkit: start Redis: %v", err)
	}
	removeAfter(t, server.container)

	outage := newOutage(t, server.container, "6379/tcp", server.address, pingRedis)
	client := openRedis(t, outage.proxy.address)
	t.Cleanup(outage.proxy.down)
	return DedicatedRedis{Redis: client, Outage: outage}
}

func newOutage(t testing.TB, container testcontainers.Container, port, address string,
	ping func(string) func(context.Context) error,
) *Outage {
	t.Helper()
	proxy, err := newProxy(address)
	if err != nil {
		t.Fatalf("testkit: listen for the server: %v", err)
	}
	t.Cleanup(proxy.down)
	return &Outage{container: container, port: port, proxy: proxy, ping: ping}
}

// removeAfter removes the container, and its data, when the test ends.
func removeAfter(t testing.TB, container testcontainers.Container) {
	t.Cleanup(func() {
		if err := testcontainers.TerminateContainer(container, testcontainers.StopTimeout(0)); err != nil {
			t.Errorf("testkit: remove the container: %v", err)
		}
	})
}

// migrateTemplate applies the migrations of the server module.
func migrateTemplate(ctx context.Context, address string) error {
	root, err := serverDir()
	if err != nil {
		return fmt.Errorf("find the migrations: %w", err)
	}
	return applyMigrations(ctx, postgresDSN(address, templateDatabase), filepath.Join(root, "migrations"))
}
