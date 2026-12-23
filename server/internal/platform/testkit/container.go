package testkit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
)

const (
	// readyTimeout bounds the wait for a server once its container runs.
	// Pulling the image comes before, under startTimeout.
	readyTimeout = time.Minute
	// logTail is how much of the log of a failed container goes into the error.
	logTail = 15
)

var errStopped = errors.New("the container is no longer running")

// secretLine matches log lines that must not reach the output of a test.
var secretLine = regexp.MustCompile(`(?i)password|postgres(ql)?://`)

// publish makes a port of the container reachable from this machine only. Any
// other binding would offer servers without protection to the whole network. A
// hostPort of "0" lets Docker choose one.
func publish(port, hostPort string) testcontainers.CustomizeRequestOption {
	return testcontainers.WithHostConfigModifier(func(config *container.HostConfig) {
		config.PortBindings = network.PortMap{
			network.MustParsePort(port): {{HostIP: netip.AddrFrom4([4]byte{127, 0, 0, 1}), HostPort: hostPort}},
		}
	})
}

// address is where the test reaches a published port.
func address(ctx context.Context, server testcontainers.Container, port string) (string, error) {
	mapped, err := server.MappedPort(ctx, port)
	if err != nil {
		return "", err
	}
	return net.JoinHostPort("127.0.0.1", mapped.Port()), nil
}

// awaitServer waits until the server answers ping, and gives up as soon as its
// container stops.
func awaitServer(ctx context.Context, server testcontainers.Container, ping func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()

	return waitReady(ctx, func(attempt context.Context) error {
		err := ping(attempt)
		if err == nil {
			return nil
		}
		if state, stateErr := server.State(ctx); stateErr == nil && !state.Running {
			return fmt.Errorf("%w: %w", errStopped, err)
		}
		return err
	})
}

// abandon removes a container that failed to start, and adds what it last
// logged to the error. It works after ctx has expired, which is often why the
// start failed.
func abandon(ctx context.Context, server testcontainers.Container, cause error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stepTimeout)
	defer cancel()

	tail := lastLines(ctx, server)
	if err := testcontainers.TerminateContainer(server, testcontainers.StopTimeout(0)); err != nil {
		cause = errors.Join(cause, fmt.Errorf("remove the container: %w", err))
	}
	if tail == "" {
		return cause
	}
	return fmt.Errorf("%w\nlast log lines of the container:\n%s", cause, tail)
}

// lastLines returns nothing when the log cannot be read: the error that led
// here matters more.
func lastLines(ctx context.Context, server testcontainers.Container) string {
	logs, err := server.Logs(ctx)
	if err != nil {
		return ""
	}
	defer func() { _ = logs.Close() }()
	content, err := io.ReadAll(logs)
	if err != nil {
		return ""
	}

	var lines []string
	for line := range strings.Lines(string(content)) {
		if line = strings.TrimSpace(line); line != "" && !secretLine.MatchString(line) {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines[max(0, len(lines)-logTail):], "\n")
}
