// Package ratelimit limits the requests accepted in any window of time, for
// each scope and subject (ADR 0007). It counts in redis-state, which the
// instances share. When a call to redis-state fails, the instance counts that
// request in its own memory. It knows nothing of the routes or of who the
// subjects are.
//
// # Window
//
// The window slides: a request is accepted if fewer than the limit were
// accepted in the window before it. An accepted one leaves the window exactly
// that long after it was accepted. Refused requests are not recorded.
//
// # Clock
//
// In redis-state the time is that of its own clock, read by the script, so the
// instances agree on the window whatever their clocks say, and it is the clock
// that expires the keys. In memory it is the monotonic clock of the instance.
//
// # A call that fails
//
// A call to redis-state has a time limit, which covers the wait for a
// connection, and the request of one that fails is counted in memory. So a
// request can move to memory with a healthy redis-state, when so many come at
// once that it gets no connection in time.
//
// What redis-state and each memory count is kept apart, so the counts add up
// across a move between them: a subject can get up to the limit times
// (1 + instances) in one window, the limit from redis-state and the limit from
// the memory of each instance. Emptying redis-state, or restarting an instance
// while it counts in memory, loses a count and can add the limit again.
//
// A call that ran out of time may still be run by Redis afterwards. Its request
// is then counted in both places, also one that memory refused, so the subject
// may have less left in redis-state than it used.
//
// # Logs
//
// The keys hold the subject, which may be an IP address: neither a key, a
// subject, an error of the client nor the address of Redis is ever logged.
package ratelimit

import (
	"context"
	"log/slog"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// Rule is how many requests are accepted in any window of that length.
type Rule struct {
	Limit  int
	Window time.Duration
}

// counter records requests. take records one under key if the rule allows it,
// and returns zero, or else records nothing and returns how long until it would
// be accepted.
type counter interface {
	take(ctx context.Context, key string, rule Rule) (wait time.Duration, err error)
}

// Limiter is the limiter of one instance.
type Limiter struct {
	shared  counter
	local   *memory
	timeout time.Duration
	state   state
}

// New returns a Limiter that counts in the Redis of client, whose pool nothing
// else should use, so that a slow Redis takes no connection from other work.
// Each call takes at most timeout. localCounters is how many counters the
// memory of the instance holds at most.
func New(client *goredis.Client, timeout time.Duration, localCounters int, logger *slog.Logger) *Limiter {
	return &Limiter{
		shared:  &redisCounter{client: client},
		local:   newMemory(localCounters),
		timeout: timeout,
		state:   state{logger: logger, now: time.Now},
	}
}

// Allow records a request of subject in scope, if rule allows one. Each scope
// and subject are counted apart. Refused, it returns how long until the next
// one is accepted, if no other is accepted meanwhile.
//
// scope is a fixed name without ":", such as the name of a route.
func (l *Limiter) Allow(ctx context.Context, rule Rule, scope, subject string) (wait time.Duration, allowed bool) {
	key := "ratelimit:v1:" + scope + ":" + subject
	// A client that leaves does not cancel the call, which would cost the
	// connection and look like a failure of Redis.
	call, cancel := context.WithTimeout(context.WithoutCancel(ctx), l.timeout)
	defer cancel()

	wait, err := l.shared.take(call, key, rule)
	l.state.observe(ctx, err)
	if err != nil {
		// Memory does not fail.
		wait, _ = l.local.take(ctx, key, rule)
	}
	return wait, wait <= 0
}

// With returns a limiter of one rule.
func (l *Limiter) With(rule Rule) Ruled {
	return Ruled{limiter: l, rule: rule}
}

// Ruled is a Limiter with the rule already chosen.
type Ruled struct {
	limiter *Limiter
	rule    Rule
}

// Allow is Limiter.Allow with the rule of r.
func (r Ruled) Allow(ctx context.Context, scope, subject string) (time.Duration, bool) {
	return r.limiter.Allow(ctx, r.rule, scope, subject)
}

// logEvery is the least time between two lines about where the counting is done.
const logEvery = 10 * time.Second

// state logs that counting moved to memory, and that it moved back. A line says
// where it is now, and no two are closer than logEvery: a change within that
// time is logged by a later request, if it still holds.
type state struct {
	logger *slog.Logger
	now    func() time.Time

	mu sync.Mutex
	// degraded is what the last line said.
	degraded bool
	last     time.Time
}

func (s *state) observe(ctx context.Context, err error) {
	s.mu.Lock()
	now := s.now()
	if degraded := err != nil; degraded == s.degraded || !s.last.IsZero() && now.Sub(s.last) < logEvery {
		s.mu.Unlock()
		return
	}
	s.degraded, s.last = err != nil, now
	s.mu.Unlock()

	if err != nil {
		s.logger.WarnContext(ctx, "rate limit counting in the memory of this instance", "cause", cause(err))
		return
	}
	s.logger.InfoContext(ctx, "rate limit counting in redis-state again")
}
