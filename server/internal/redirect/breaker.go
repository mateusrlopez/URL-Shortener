package redirect

import (
	"sync"
	"time"
)

// The circuit breaker of redis-cache (ADR 0003).
//
// Closed, calls go to Redis, and a run of consecutive failures opens it. Open,
// no call is made. After the pause, one lookup probes Redis while all other
// calls are still refused: it is half-open. A probe that succeeds closes it,
// and one that fails opens it for another whole pause.
//
// What counts as a failure of Redis, see classify:
//
//   - A success: an answer from a healthy server, which includes redis.Nil,
//     WRONGTYPE and an entry that cannot be decoded.
//   - A failure: a time limit, a connection error, a full client pool, any
//     other error reply, such as LOADING, and a panic.
//   - Neither: a call that the deadline of its own request cut short, before
//     the Redis limit. It does not count and does not reset the count. A probe
//     that ends so leaves the breaker open with its pause already over, so
//     that the next lookup probes.
//
// Every change of state starts a new generation, and a result only counts in
// the generation that let its call through. So a call that started before the
// breaker opened cannot close it, extend the pause, take the place of the
// probe or count after the recovery.
type breaker struct {
	threshold int
	pause     time.Duration
	metrics   breakerMetrics
	// now is time.Now outside tests. Its monotonic reading measures the pause.
	now func() time.Time

	// mu is never held during a call to Redis.
	mu         sync.Mutex
	state      breakerState
	generation uint64
	failures   int
	openedAt   time.Time
}

type breakerMetrics interface {
	BreakerClosed()
	BreakerOpened()
	BreakerHalfOpened()
}

type breakerState int

const (
	closed breakerState = iota
	open
	halfOpen
)

// outcome is what a call says about Redis.
type outcome int

const (
	// failed is the zero value: a call that panics leaves it.
	failed outcome = iota
	succeeded
	unknown
)

// pass is the permission for one call, which settle must get back.
type pass struct{ generation uint64 }

func newBreaker(threshold int, pause time.Duration, metrics breakerMetrics) *breaker {
	return &breaker{threshold: threshold, pause: pause, metrics: metrics, now: time.Now}
}

// allow reports whether a call may be made. With mayProbe, the call may become
// the probe.
func (b *breaker) allow(mayProbe bool) (pass, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case b.state == closed:
	case b.state == open && mayProbe && b.now().Sub(b.openedAt) >= b.pause:
		b.change(halfOpen)
	default:
		return pass{}, false
	}
	return pass{b.generation}, true
}

// settle takes the outcome of a call that allow let through.
func (b *breaker) settle(p pass, o outcome) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if p.generation != b.generation {
		return
	}
	// In the current generation, a half-open breaker has only one call out:
	// the probe.
	switch {
	case b.state == halfOpen && o == succeeded:
		b.change(closed)
	case b.state == halfOpen && o == failed:
		b.openedAt = b.now()
		b.change(open)
	case b.state == halfOpen:
		b.change(open)
	case o == succeeded:
		b.failures = 0
	case o == failed:
		b.failures++
		if b.failures >= b.threshold {
			b.openedAt = b.now()
			b.change(open)
		}
	}
}

// change must be called with mu held, which keeps the metrics in the order of
// the changes.
func (b *breaker) change(to breakerState) {
	b.state = to
	b.generation++
	b.failures = 0
	switch to {
	case closed:
		b.metrics.BreakerClosed()
	case open:
		b.metrics.BreakerOpened()
	case halfOpen:
		b.metrics.BreakerHalfOpened()
	}
}
