package testkit

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
)

// redisImage is the one of deploy/compose.yaml.
const redisImage = "redis:8.12.2-alpine3.23"

// Redis is a Redis server that only one test holds at a time.
type Redis struct {
	// Addr is host:port, for a test that needs its own client.
	Addr string
	// Client has the default settings of go-redis.
	Client *redis.Client
}

// redisRole is one of the two Redis servers of the system, with the servers of
// that kind that no test holds.
type redisRole struct {
	// command is the one of the service in deploy/compose.yaml.
	command []string

	mu   sync.Mutex
	idle []*redisServer
}

type redisServer struct {
	container testcontainers.Container
	address   string
	// admin empties a shared server between tests.
	admin *redis.Client
	// config is the configuration at startup, to notice a test that changed it.
	config map[string]string
}

var (
	cacheRole = &redisRole{command: []string{
		"redis-server",
		"--maxmemory", "128mb",
		"--maxmemory-policy", "allkeys-lru",
		"--save", "",
		"--appendonly", "no",
	}}
	stateRole = &redisRole{command: []string{
		"redis-server",
		"--maxmemory-policy", "noeviction",
		"--appendonly", "yes",
		"--appendfsync", "everysec",
		"--save", "",
	}}
)

// RedisCache returns an empty Redis configured as redis-cache: it evicts keys
// and saves nothing.
func RedisCache(t testing.TB) Redis {
	t.Helper()
	return cacheRole.lend(t)
}

// RedisState returns an empty Redis configured as redis-state: it never evicts
// keys and has an append-only file.
func RedisState(t testing.TB) Redis {
	t.Helper()
	return stateRole.lend(t)
}

// lend gives the test a server of its own until it ends. A server is started
// only when none is idle, so there are never more than the tests that run at
// the same time.
func (r *redisRole) lend(t testing.TB) Redis {
	t.Helper()
	requireDocker(t)

	server := r.take()
	if server == nil {
		var err error
		if server, err = r.start(); err != nil {
			t.Fatalf("testkit: start Redis: %v", err)
		}
	}
	// Registered first, so that it runs after the client of the test closes.
	t.Cleanup(func() { r.giveBack(t, server) })
	return openRedis(t, server.address)
}

func openRedis(t testing.TB, address string) Redis {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: address})
	t.Cleanup(func() {
		if err := client.Close(); err != nil && !errors.Is(err, redis.ErrClosed) {
			t.Errorf("testkit: close the Redis client: %v", err)
		}
	})
	return Redis{Addr: address, Client: client}
}

func (r *redisRole) take() *redisServer {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.idle) == 0 {
		return nil
	}
	server := r.idle[len(r.idle)-1]
	r.idle = r.idle[:len(r.idle)-1]
	return server
}

// giveBack empties the server for the next test. One that cannot be emptied,
// or whose configuration changed, is removed instead of reused.
func (r *redisRole) giveBack(t testing.TB, server *redisServer) {
	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()

	if err := server.reset(ctx); err != nil {
		t.Logf("testkit: removing a Redis that cannot be reused: %v", err)
		_ = server.admin.Close()
		if err := testcontainers.TerminateContainer(server.container, testcontainers.StopTimeout(0)); err != nil {
			t.Errorf("testkit: remove Redis: %v", err)
		}
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.idle = append(r.idle, server)
}

func (s *redisServer) reset(ctx context.Context) error {
	var config *redis.MapStringStringCmd
	_, err := s.admin.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		// Clients the test built from Addr and left open must not write into
		// the next test. The admin connection itself is skipped.
		pipe.ClientKillByFilter(ctx, "TYPE", "normal")
		pipe.ClientKillByFilter(ctx, "TYPE", "pubsub")
		pipe.FlushAll(ctx)
		pipe.ScriptFlush(ctx)
		pipe.FunctionFlush(ctx)
		pipe.ConfigResetStat(ctx)
		config = pipe.ConfigGet(ctx, "*")
		return nil
	})
	if err != nil {
		return err
	}
	if !maps.Equal(config.Val(), s.config) {
		return errors.New("its configuration changed")
	}
	return nil
}

func (r *redisRole) start() (*redisServer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	// The data lives in memory: it is thrown away with the container.
	server, err := r.run(ctx, testcontainers.WithTmpfs(map[string]string{"/data": "rw"}))
	if err != nil {
		return nil, err
	}

	// One connection, open for as long as the process, so that the reset does
	// not dial every time.
	server.admin = redis.NewClient(&redis.Options{Addr: server.address, PoolSize: 1})
	if server.config, err = server.admin.ConfigGet(ctx, "*").Result(); err != nil {
		return nil, err
	}
	return server, nil
}

// run returns a server that accepts connections.
func (r *redisRole) run(ctx context.Context, opts ...testcontainers.ContainerCustomizer) (*redisServer, error) {
	opts = append([]testcontainers.ContainerCustomizer{
		testcontainers.WithCmd(slices.Clone(r.command)...),
		// waitReady replaces the module's strategy, which reads the logs and
		// would be satisfied by the lines of before a restart.
		testcontainers.CustomizeRequestOption(func(request *testcontainers.GenericContainerRequest) error {
			request.WaitingFor = nil
			return nil
		}),
	}, opts...)

	var container *tcredis.RedisContainer
	err := recovered(func() (err error) {
		container, err = tcredis.Run(ctx, redisImage, opts...)
		return err
	})
	if err != nil {
		return nil, err
	}
	address, err := container.PortEndpoint(ctx, "6379/tcp", "")
	if err != nil {
		return nil, err
	}
	if err := waitReady(ctx, pingRedis(address)); err != nil {
		return nil, err
	}
	return &redisServer{container: container, address: address}, nil
}

func pingRedis(address string) func(context.Context) error {
	return func(ctx context.Context) error {
		client := redis.NewClient(&redis.Options{Addr: address})
		defer func() { _ = client.Close() }()
		return client.Ping(ctx).Err()
	}
}
