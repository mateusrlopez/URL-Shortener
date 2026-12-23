package testkit

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

func TestPortsArePublishedOnLoopbackOnly(t *testing.T) {
	t.Parallel()
	requireDocker(t)
	ctx := context.Background()

	postgresShared, err := sharedPostgres()
	if err != nil {
		t.Fatal(err)
	}
	redisShared, err := privateRole().start() //nolint:contextcheck // as lend does
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = redisShared.admin.Close()
		if err := testcontainers.TerminateContainer(redisShared.container, testcontainers.StopTimeout(0)); err != nil {
			t.Error(err)
		}
	})
	postgresDedicated := DedicatedPostgres(t)
	redisDedicated := DedicatedRedisState(t)

	for name, server := range map[string]struct {
		container testcontainers.Container
		address   string
	}{
		"shared PostgreSQL":    {postgresShared.container, postgresShared.address},
		"shared Redis":         {redisShared.container, redisShared.address},
		"dedicated PostgreSQL": {postgresDedicated.container, postgresDedicated.address},
		"dedicated Redis":      {redisDedicated.container, redisDedicated.address},
	} {
		if !strings.HasPrefix(server.address, "127.0.0.1:") {
			t.Errorf("%s: the address is not 127.0.0.1", name)
		}
		info, err := server.container.Inspect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		published := 0
		for port, bindings := range info.NetworkSettings.Ports {
			for _, binding := range bindings {
				published++
				if !binding.HostIP.IsLoopback() {
					t.Errorf("%s: port %s is published on %q", name, port, binding.HostIP)
				}
			}
		}
		if published == 0 {
			t.Errorf("%s: no published port", name)
		}
	}
}

// capture keeps the container that a start creates, to look for it afterwards.
func capture(created *testcontainers.Container) testcontainers.CustomizeRequestOption {
	return testcontainers.WithAdditionalLifecycleHooks(testcontainers.ContainerLifecycleHooks{
		PostCreates: []testcontainers.ContainerHook{
			func(_ context.Context, container testcontainers.Container) error {
				*created = container
				return nil
			},
		},
	})
}

// checkFailedStart checks what the testkit says and leaves behind when a server
// exits at startup.
func checkFailedStart(t *testing.T, err error, took time.Duration, flag string, created testcontainers.Container) {
	t.Helper()
	if err == nil {
		t.Fatal("a server with an invalid flag started")
	}
	// Far below readyTimeout: the exit is noticed, not waited out.
	if took > 30*time.Second {
		t.Errorf("failed after %s", took)
	}
	for _, part := range []string{"last log lines", flag} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not mention %q", err, part)
		}
	}
	if secretLine.MatchString(err.Error()) {
		t.Errorf("error %q shows a password or a DSN", err)
	}
	if created == nil {
		t.Fatal("no container was created")
	}
	if _, err := created.State(context.Background()); err == nil {
		t.Error("the container that failed to start is still there")
	}
}

func TestRedisThatCannotStart(t *testing.T) {
	t.Parallel()
	requireDocker(t)
	role := &redisRole{command: []string{"redis-server", "--no-such-flag", "yes"}}

	var created testcontainers.Container
	begun := time.Now()
	_, err := role.run(context.Background(), capture(&created))
	checkFailedStart(t, err, time.Since(begun), "no-such-flag", created)

	_, first := role.acquire() //nolint:contextcheck // as lend does
	begun = time.Now()
	_, second := role.acquire() //nolint:contextcheck // as lend does
	if first == nil || second == nil || first.Error() != second.Error() {
		t.Errorf("errors = %v and %v, want the same one twice", first, second)
	}
	if took := time.Since(begun); took > 100*time.Millisecond {
		t.Errorf("the second attempt took %s, want none", took)
	}
}

func TestPostgresThatCannotStart(t *testing.T) {
	t.Parallel()
	requireDocker(t)

	var created testcontainers.Container
	begun := time.Now()
	_, _, err := startPostgres(context.Background(),
		testcontainers.WithCmdArgs("-c", "no_such_setting=1"), capture(&created))
	checkFailedStart(t, err, time.Since(begun), "no_such_setting", created)
}
