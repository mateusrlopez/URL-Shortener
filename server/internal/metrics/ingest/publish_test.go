package ingest

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/stream"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// leftOver counts the events dropped at shutdown. Any other count is a nil
// method, and panics.
type leftOver struct {
	Metrics
	n int
}

func (l *leftOver) EventsDroppedBufferShutdown(n int) { l.n += n }

// AC-OPS-07, AC-EVT-06: with no time left no call is started, also for a batch
// that fills up before the publisher sees that it has to stop.
func TestNoCallWithoutTimeLeft(t *testing.T) {
	client := testkit.RedisState(t).Client
	counted := &leftOver{}
	abandon := make(chan struct{})
	close(abandon)
	p := &Publisher{client: client, timeout: time.Second, metrics: counted, abandon: abandon}

	p.publish(context.Background(), make([]store.Event, 3))

	if counted.n != 3 {
		t.Errorf("dropped at shutdown = %d, want 3", counted.n)
	}
	if n, err := client.Exists(t.Context(), stream.Key).Result(); err != nil || n != 0 {
		t.Errorf("stream exists = %d, %v; want none", n, err)
	}
}

// The log says what kind of failure it was, with no name or address.
func TestCause(t *testing.T) {
	lookup := func(e net.DNSError) error {
		e.Name, e.Server = "redis-state", "192.0.2.1:53"
		return &net.OpError{Op: "dial", Err: &e}
	}
	for want, err := range map[string]error{
		"DNS lookup: no such host":          lookup(net.DNSError{IsNotFound: true}),
		"DNS lookup: timeout":               lookup(net.DNSError{IsTimeout: true}),
		"DNS lookup failed":                 lookup(net.DNSError{}),
		"other error (*errors.errorString)": errors.New("from 192.0.2.1"),
	} {
		if got := cause(err); got != want {
			t.Errorf("cause = %q, want %q", got, want)
		}
	}
}
