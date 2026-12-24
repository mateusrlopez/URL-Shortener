package testkit

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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
	// failure is why the first server that did not start did not.
	failure error
}

type redisServer struct {
	container testcontainers.Container
	address   string
	// admin empties a shared server between tests.
	admin *redis.Client
	// config and acl are those at startup, to notice a test that changed them.
	config map[string]string
	acl    []string
}

const (
	// adminName names the connections of the testkit.
	adminName = "testkit-admin"
	// leftoverGrace is how long the server has to notice that the connections
	// of a test were closed.
	leftoverGrace = 500 * time.Millisecond
)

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
		"--maxmemory", "512mb",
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

	server, err := r.acquire()
	if err != nil {
		t.Fatalf("testkit: start Redis: %v", err)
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

// acquire takes an idle server, or starts one. After a start has failed it
// does not try again: every later test fails at once, with the same reason.
func (r *redisRole) acquire() (*redisServer, error) {
	if server := r.take(); server != nil {
		return server, nil
	}
	if err := r.failed(); err != nil {
		return nil, err
	}
	server, err := r.start()
	if err != nil {
		return nil, r.fail(err)
	}
	return server, nil
}

func (r *redisRole) failed() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failure
}

// fail records err and returns the first failure of the role.
func (r *redisRole) fail(err error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failure == nil {
		r.failure = err
	}
	return r.failure
}

// giveBack empties the server for the next test. One that cannot be emptied,
// that a test left connected to, or whose configuration or ACLs changed, is
// removed instead of reused.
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
	if err := s.awaitAlone(ctx); err != nil {
		return err
	}
	var config *redis.MapStringStringCmd
	var acl *redis.StringSliceCmd
	_, err := s.admin.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.FlushAll(ctx)
		pipe.ScriptFlush(ctx)
		pipe.FunctionFlush(ctx)
		pipe.ConfigResetStat(ctx)
		config = pipe.ConfigGet(ctx, "*")
		acl = pipe.ACLList(ctx)
		return nil
	})
	if err != nil {
		return err
	}
	if !maps.Equal(config.Val(), s.config) {
		return errors.New("its configuration changed")
	}
	if !slices.Equal(acl.Val(), s.acl) {
		return errors.New("its ACLs changed")
	}
	return nil
}

// awaitAlone returns when the only connection is that of the testkit. A client
// that a test left open would connect again after being killed, and reach the
// next test, so such a server cannot be reused.
func (s *redisServer) awaitAlone(ctx context.Context) error {
	deadline := time.Now().Add(leftoverGrace)
	for {
		clients, err := s.admin.ClientList(ctx).Result()
		if err != nil {
			return err
		}
		if onlyAdmin(clients) {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("the test left connections open")
		}
		time.Sleep(time.Millisecond)
	}
}

// onlyAdmin reports whether every line of CLIENT LIST, one for each connection,
// is of the testkit. There may be several: go-redis keeps more than one.
func onlyAdmin(clients string) bool {
	for line := range strings.Lines(clients) {
		if !strings.Contains(line, " name="+adminName+" ") {
			return false
		}
	}
	return true
}

func (r *redisRole) start() (*redisServer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	// The data lives in memory: it is thrown away with the container.
	server, err := r.run(ctx, testcontainers.WithTmpfs(map[string]string{"/data": "rw"}))
	if err != nil {
		return nil, err
	}

	// Open for as long as the process, so that the reset does not dial every
	// time. The name tells its connections from those of the tests.
	server.admin = redis.NewClient(&redis.Options{Addr: server.address, PoolSize: 1, ClientName: adminName})
	server.config, err = server.admin.ConfigGet(ctx, "*").Result()
	if err == nil {
		server.acl, err = server.admin.ACLList(ctx).Result()
	}
	if err != nil {
		_ = server.admin.Close()
		return nil, abandon(ctx, server.container, err)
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
		publish("6379/tcp", "0"),
	}, opts...)

	var container *tcredis.RedisContainer
	err := recovered(func() (err error) {
		container, err = tcredis.Run(ctx, redisImage, opts...)
		return err
	})
	var reached string
	if err == nil {
		reached, err = address(ctx, container, "6379/tcp")
	}
	if err == nil {
		err = awaitServer(ctx, container, pingRedis(reached))
	}
	if err != nil {
		// The module returns the container it could not start.
		if container != nil {
			err = abandon(ctx, container, err)
		}
		return nil, err
	}
	return &redisServer{container: container, address: reached}, nil
}

func pingRedis(address string) func(context.Context) error {
	return func(ctx context.Context) error {
		// Not through go-redis, which logs a line for every failed dial and
		// would bury the error of a server that does not start.
		var dialer net.Dialer
		conn, err := dialer.DialContext(ctx, "tcp", address)
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		if deadline, ok := ctx.Deadline(); ok {
			if err := conn.SetDeadline(deadline); err != nil {
				return err
			}
		}
		if _, err := io.WriteString(conn, "PING\r\n"); err != nil {
			return err
		}
		reply, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			return err
		}
		if reply != "+PONG\r\n" {
			return fmt.Errorf("PING answered %q", reply)
		}
		return nil
	}
}
