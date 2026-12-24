package redirect

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// replyError is an error reply of Redis.
type replyError string

func (e replyError) Error() string { return string(e) }
func (replyError) RedisError()     {}

// changes records the states that the breaker entered.
type changes struct {
	mu     sync.Mutex
	states []breakerState
}

func (c *changes) add(s breakerState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.states = append(c.states, s)
}
func (c *changes) BreakerClosed()     { c.add(closed) }
func (c *changes) BreakerOpened()     { c.add(open) }
func (c *changes) BreakerHalfOpened() { c.add(halfOpen) }

func (c *changes) expect(t *testing.T, want ...breakerState) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Equal(c.states, want) {
		t.Errorf("states entered = %v, want %v", c.states, want)
	}
}

type testBreaker struct {
	*breaker
	entered *changes
	elapsed atomic.Int64
}

func newTestBreaker() *testBreaker {
	b := &testBreaker{entered: &changes{}}
	b.breaker = newBreaker(10, time.Second, b.entered)
	start := time.Now()
	b.now = func() time.Time { return start.Add(time.Duration(b.elapsed.Load())) }
	return b
}

func (b *testBreaker) advance(d time.Duration) { b.elapsed.Add(int64(d)) }

// call lets one call through and settles it. It reports whether it was let.
func (b *testBreaker) call(o outcome) bool {
	p, ok := b.allow(true)
	if ok {
		b.settle(p, o)
	}
	return ok
}

func (b *testBreaker) pass(t *testing.T, mayProbe bool) pass {
	t.Helper()
	p, ok := b.allow(mayProbe)
	if !ok {
		t.Fatal("the call was not let through")
	}
	return p
}

func (b *testBreaker) trip(t *testing.T) {
	t.Helper()
	for range 10 {
		if !b.call(failed) {
			t.Fatal("open too early")
		}
	}
	if b.call(succeeded) {
		t.Fatal("not open after 10 failures")
	}
}

// AC-OPS-01: 10 failures in a row open it, and a success starts the count
// again. A call that says nothing does neither.
func TestBreakerOpensAfterFailuresInARow(t *testing.T) {
	t.Parallel()
	b := newTestBreaker()
	for range 3 {
		for range 9 {
			b.call(failed)
		}
		b.call(succeeded)
	}
	b.entered.expect(t)
	for range 9 {
		b.call(failed)
	}
	b.call(unknown)
	b.entered.expect(t)
	b.call(failed)
	b.entered.expect(t, open)
}

// AC-OPS-01, AC-OPS-02: after the pause one call probes. Its failure opens for
// another whole pause, and its success closes.
func TestBreakerProbe(t *testing.T) {
	t.Parallel()
	b := newTestBreaker()
	b.trip(t)
	b.advance(time.Second - time.Nanosecond)
	if b.call(succeeded) {
		t.Fatal("probed before the pause ended")
	}
	b.advance(time.Nanosecond)
	if _, ok := b.allow(false); ok {
		t.Fatal("a call that may not probe was let through")
	}
	probe := b.pass(t, true)
	for range 100 {
		if b.call(succeeded) {
			t.Fatal("a second call during the probe")
		}
	}
	// The pause counts from the failure of the probe, not from the opening.
	b.advance(time.Hour)
	b.settle(probe, failed)
	b.advance(time.Second - time.Nanosecond)
	if b.call(succeeded) {
		t.Fatal("probed again before a whole pause")
	}
	b.advance(time.Nanosecond)
	if !b.call(succeeded) {
		t.Fatal("no second probe")
	}
	b.entered.expect(t, open, halfOpen, open, halfOpen, closed)
	// The count starts again.
	b.trip(t)
}

// A probe that says nothing about Redis leaves the breaker ready for the next.
func TestBreakerProbeCutShort(t *testing.T) {
	t.Parallel()
	b := newTestBreaker()
	b.trip(t)
	b.advance(time.Second)
	if !b.call(unknown) {
		t.Fatal("no probe")
	}
	if !b.call(succeeded) {
		t.Fatal("stuck after a probe that was cut short")
	}
	b.entered.expect(t, open, halfOpen, open, halfOpen, closed)
}

// Results of calls that started before a change of state do not count.
func TestBreakerLateResults(t *testing.T) {
	t.Parallel()
	b := newTestBreaker()
	var before []pass
	for range 60 {
		before = append(before, b.pass(t, true))
	}
	late := func(o outcome) {
		for _, p := range before[:10] {
			b.settle(p, o)
		}
		before = before[10:]
	}
	b.trip(t)

	// Open: they do not close it, nor extend the pause.
	b.advance(time.Second / 2)
	late(succeeded)
	late(failed)
	if b.call(succeeded) {
		t.Fatal("a late success closed the breaker")
	}
	b.advance(time.Second / 2)
	probe := b.pass(t, true)
	// Half-open: they do not settle the probe.
	late(succeeded)
	late(failed)
	if b.call(succeeded) {
		t.Fatal("a late result took the place of the probe")
	}
	b.settle(probe, succeeded)
	// Closed again: they do not count.
	late(failed)
	for range 9 {
		b.call(failed)
	}
	// Nor reset the count.
	late(succeeded)
	b.call(failed)
	b.entered.expect(t, open, halfOpen, closed, open)
}

// Hundreds of calls at once open it once, probe once and close once.
func TestBreakerConcurrent(t *testing.T) {
	t.Parallel()
	b := newTestBreaker()
	const calls = 500
	atOnce := func(f func()) {
		var group sync.WaitGroup
		for range calls {
			group.Go(f)
		}
		group.Wait()
	}

	var passes []pass
	for range calls {
		passes = append(passes, b.pass(t, true))
	}
	var next atomic.Int32
	atOnce(func() { b.settle(passes[next.Add(1)-1], failed) })
	b.entered.expect(t, open)

	b.advance(time.Second)
	probes := make(chan pass, calls)
	atOnce(func() {
		if p, ok := b.allow(true); ok {
			probes <- p
		}
	})
	if len(probes) != 1 {
		t.Fatalf("%d probes, want 1", len(probes))
	}
	probe := <-probes

	var let atomic.Int32
	var group sync.WaitGroup
	group.Go(func() { b.settle(probe, succeeded) })
	atOnce(func() {
		if b.call(succeeded) {
			let.Add(1)
		}
	})
	group.Wait()
	b.entered.expect(t, open, halfOpen, closed)
	if !b.call(succeeded) {
		t.Error("not closed")
	}
}

// What counts as a failure of Redis.
func TestClassify(t *testing.T) {
	t.Parallel()
	later, cancel := context.WithTimeout(t.Context(), time.Hour)
	defer cancel()
	over, cancelOver := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelOver()

	for name, test := range map[string]struct {
		ctx  context.Context
		cut  bool
		err  error
		want outcome
	}{
		"answer":                      {later, false, nil, succeeded},
		"nil reply":                   {later, false, redis.Nil, succeeded},
		"wrong type":                  {later, false, replyError("WRONGTYPE Operation against a key"), succeeded},
		"loading":                     {later, false, replyError("LOADING Redis is loading the dataset in memory"), failed},
		"out of memory":               {later, false, replyError("OOM command not allowed"), failed},
		"time limit of Redis":         {over, false, context.DeadlineExceeded, failed},
		"connection":                  {later, false, io.EOF, failed},
		"full pool":                   {later, false, redis.ErrPoolTimeout, failed},
		"request deadline":            {over, true, context.DeadlineExceeded, unknown},
		"error before its deadline":   {later, true, io.EOF, failed},
		"reply at a passed deadline":  {over, true, replyError("LOADING"), failed},
		"success at a passed request": {over, true, nil, succeeded},
		"wrapped":                     {later, false, errors.Join(redis.Nil), succeeded},
	} {
		if got := classify(test.ctx, test.cut, test.err); got != test.want {
			t.Errorf("%s: %v, want %v", name, got, test.want)
		}
	}
}
