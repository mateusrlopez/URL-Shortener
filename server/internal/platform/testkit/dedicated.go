package testkit

import (
	"context"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/testcontainers/testcontainers-go"
)

// Outage breaks and restores a dedicated server. Its address stays the same,
// so pools and clients recover as they would in the environment.
type Outage struct {
	container testcontainers.Container
	docker    *testcontainers.DockerClient
	address   string
	ping      func(address string) func(context.Context) error
	paused    bool
}

// Stop shuts the server down: connections end, and new ones are refused.
func (o *Outage) Stop(t testing.TB) {
	t.Helper()
	o.Resume(t)
	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()

	grace := 10 * time.Second
	if err := o.container.Stop(ctx, &grace); err != nil {
		t.Fatalf("testkit: stop the server: %v", err)
	}
}

// Start brings a stopped server back and returns when it accepts connections.
// Only what the server persists is still there.
func (o *Outage) Start(t testing.TB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	if err := o.container.Start(ctx); err != nil {
		t.Fatalf("testkit: start the server again: %v", err)
	}
	if err := waitReady(ctx, o.ping(o.address)); err != nil {
		t.Fatalf("testkit: start the server again: %v", err)
	}
}

// Pause freezes the server: connections stay open, and nothing answers until
// Resume.
func (o *Outage) Pause(t testing.TB) {
	t.Helper()
	if o.paused {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()

	if _, err := o.docker.ContainerPause(ctx, o.container.GetContainerID(), client.ContainerPauseOptions{}); err != nil {
		t.Fatalf("testkit: pause the server: %v", err)
	}
	o.paused = true
}

// Resume lets a paused server go on. It does nothing to one that is not paused.
func (o *Outage) Resume(t testing.TB) {
	t.Helper()
	if !o.paused {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()

	if _, err := o.docker.ContainerUnpause(ctx, o.container.GetContainerID(), client.ContainerUnpauseOptions{}); err != nil {
		t.Fatalf("testkit: resume the server: %v", err)
	}
	o.paused = false
}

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

	var server testcontainers.Container
	var address string
	err := withFixedPort("5432/tcp", lowPort, func(fixed testcontainers.ContainerCustomizer) (err error) {
		server, address, err = startPostgres(ctx, fixed)
		return err
	})
	if err != nil {
		t.Fatalf("testkit: start PostgreSQL: %v", err)
	}
	outage := newOutage(t, server, address, pingPostgres)
	if err := migrateTemplate(ctx, address); err != nil {
		t.Fatalf("testkit: %v", err)
	}

	db := openDB(t, postgresDSN(address, templateDatabase))
	// Last registered, first run: closing the pool must not wait on a pause.
	t.Cleanup(func() { outage.Resume(t) })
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

	var server *redisServer
	err := withFixedPort("6379/tcp", lowPort, func(fixed testcontainers.ContainerCustomizer) (err error) {
		// No tmpfs: the data has to survive a restart.
		server, err = r.run(ctx, fixed)
		return err
	})
	if err != nil {
		t.Fatalf("testkit: start Redis: %v", err)
	}

	outage := newOutage(t, server.container, server.address, pingRedis)
	redisClient := openRedis(t, server.address)
	t.Cleanup(func() { outage.Resume(t) })
	return DedicatedRedis{Redis: redisClient, Outage: outage}
}

// withFixedPort publishes the port of the container on a host port that a
// restart does not change. Docker would otherwise pick another one each time.
// pick chooses the host port to try.
func withFixedPort(port string, pick func() int, run func(testcontainers.ContainerCustomizer) error) error {
	var err error
	for range 20 {
		hostPort := strconv.Itoa(pick())
		err = run(testcontainers.WithHostConfigModifier(func(config *container.HostConfig) {
			config.PortBindings = network.PortMap{
				network.MustParsePort(port): {{HostPort: hostPort}},
			}
		}))
		// Only a port that another process holds is worth another attempt.
		if err == nil || !isPortTaken(err) {
			return err
		}
	}
	return err
}

// lowPort is below the range that the system gives away by itself, so that
// nothing takes the port while the server is stopped.
func lowPort() int { return 20000 + rand.IntN(10000) }

func isPortTaken(err error) bool {
	message := err.Error()
	return strings.Contains(message, "port is already allocated") ||
		strings.Contains(message, "address already in use")
}

// newOutage also removes the container, and its data, when the test ends.
func newOutage(t testing.TB, server testcontainers.Container, address string,
	ping func(string) func(context.Context) error,
) *Outage {
	t.Helper()
	t.Cleanup(func() {
		if err := testcontainers.TerminateContainer(server, testcontainers.StopTimeout(0)); err != nil {
			t.Errorf("testkit: remove the container: %v", err)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()
	docker, err := testcontainers.NewDockerClientWithOpts(ctx)
	if err != nil {
		t.Fatalf("testkit: connect to Docker: %v", err)
	}
	t.Cleanup(func() { _ = docker.Close() })
	return &Outage{container: server, docker: docker, address: address, ping: ping}
}

// migrateTemplate applies the migrations of the server module.
func migrateTemplate(ctx context.Context, address string) error {
	root, err := serverDir()
	if err != nil {
		return fmt.Errorf("find the migrations: %w", err)
	}
	return applyMigrations(ctx, postgresDSN(address, templateDatabase), filepath.Join(root, "migrations"))
}
