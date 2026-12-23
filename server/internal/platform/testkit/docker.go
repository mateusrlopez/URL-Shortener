package testkit

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

const (
	// startTimeout covers pulling an image on a clean machine.
	startTimeout = 5 * time.Minute
	// stepTimeout bounds every other operation against a container.
	stepTimeout  = 30 * time.Second
	pollInterval = 20 * time.Millisecond
)

var checkDocker = sync.OnceValue(func() error {
	return recovered(func() error {
		provider, err := testcontainers.NewDockerProvider()
		if err != nil {
			return err
		}
		defer func() { _ = provider.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
		defer cancel()
		return provider.Health(ctx)
	})
})

// requireDocker fails the test when there is no Docker. It never skips: a
// skipped suite would look like one that passed.
func requireDocker(t testing.TB) {
	t.Helper()
	if err := checkDocker(); err != nil {
		t.Fatalf("testkit: Docker is not available, and integration tests need it: %v", err)
	}
}

// recovered turns a panic into an error, because testcontainers panics when it
// finds no Docker host at all.
func recovered(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	return f()
}

// waitReady repeats ping until it succeeds or reports that the container
// stopped. It is what tells that a server accepts connections from the test,
// also after a restart.
func waitReady(ctx context.Context, ping func(context.Context) error) error {
	for {
		attempt, cancel := context.WithTimeout(ctx, time.Second)
		err := ping(attempt)
		cancel()
		if err == nil || errors.Is(err, errStopped) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("not ready in time: %w", err)
		case <-time.After(pollInterval):
		}
	}
}
