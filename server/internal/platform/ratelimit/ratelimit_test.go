package ratelimit

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

var rule = Rule{Limit: 5, Window: 15 * time.Minute}

// client is one of its own, with a limit of each step far above that of the
// limiter, so that only the latter bounds a call.
func client(t testing.TB, addr string) *goredis.Client {
	t.Helper()
	c := goredis.NewClient(&goredis.Options{
		Addr: addr, PoolSize: 10, MaxRetries: -1, DialerRetries: 1, ContextTimeoutEnabled: true,
		ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, PoolTimeout: 10 * time.Second,
	})
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// implementations are the two counters, each with a controlled clock. The clock
// of the Redis one starts at the present, so that no key expires by itself
// during a test.
func implementations() map[string]func(t *testing.T) (counter, *clock) {
	return map[string]func(t *testing.T) (counter, *clock){
		"redis": func(t *testing.T) (counter, *clock) {
			c := &clock{now: time.Now().Truncate(time.Microsecond)}
			return &redisCounter{client: client(t, testkit.RedisState(t).Addr), now: c.Now}, c
		},
		"memory": func(*testing.T) (counter, *clock) {
			c := &clock{now: time.Now()}
			m := newMemory(10_000)
			m.now = c.Now
			return m, c
		},
	}
}

func take(t testing.TB, c counter, key string, r Rule) time.Duration {
	t.Helper()
	wait, err := c.take(t.Context(), key, r)
	if err != nil {
		t.Errorf("take: %v", err)
	}
	return wait
}

func want(t testing.TB, what string, got, wanted time.Duration) {
	t.Helper()
	if got != wanted {
		t.Errorf("%s: wait = %s, want %s", what, got, wanted)
	}
}

// AC-LIM-01, AC-LIM-03, AC-OPS-05 (partial): the same suite for redis-state and
// for the memory of an instance.
func TestBothImplementations(t *testing.T) {
	for name, setUp := range implementations() {
		t.Run(name, func(t *testing.T) {
			t.Run("the limit, and the window around its end", func(t *testing.T) {
				c, clk := setUp(t)
				for range 5 {
					want(t, "within the limit", take(t, c, "k", rule), 0)
				}
				want(t, "the sixth", take(t, c, "k", rule), rule.Window)
				clk.advance(rule.Window - time.Microsecond)
				want(t, "just before the window ends", take(t, c, "k", rule), time.Microsecond)
				clk.advance(time.Microsecond)
				for range 5 {
					want(t, "at the end of the window", take(t, c, "k", rule), 0)
				}
				want(t, "the sixth again", take(t, c, "k", rule), rule.Window)
				clk.advance(rule.Window + time.Microsecond)
				want(t, "after the window", take(t, c, "k", rule), 0)
			})

			// A fixed window would accept five more when it turns.
			t.Run("the window slides", func(t *testing.T) {
				c, clk := setUp(t)
				for range 5 {
					want(t, "one a minute", take(t, c, "k", rule), 0)
					clk.advance(time.Minute)
				}
				want(t, "at minute 5", take(t, c, "k", rule), 10*time.Minute)
				clk.advance(10 * time.Minute)
				want(t, "the first has left", take(t, c, "k", rule), 0)
				want(t, "only the first", take(t, c, "k", rule), time.Minute)
				clk.advance(time.Minute)
				want(t, "the second has left", take(t, c, "k", rule), 0)
			})

			t.Run("refused requests do not count", func(t *testing.T) {
				c, clk := setUp(t)
				for range 5 {
					take(t, c, "k", rule)
				}
				for i := range 14 {
					clk.advance(time.Minute)
					want(t, "insisting", take(t, c, "k", rule), rule.Window-time.Duration(i+1)*time.Minute)
				}
				clk.advance(time.Minute)
				for range 5 {
					want(t, "after waiting what was said", take(t, c, "k", rule), 0)
				}
			})

			t.Run("keys are apart", func(t *testing.T) {
				c, _ := setUp(t)
				for range 5 {
					take(t, c, "one", rule)
				}
				want(t, "another key", take(t, c, "other", rule), 0)
				want(t, "the first", take(t, c, "one", rule), rule.Window)
			})

			// A limit changed by configuration applies to what was counted.
			t.Run("a changed limit", func(t *testing.T) {
				c, clk := setUp(t)
				for range 5 {
					take(t, c, "k", rule)
					clk.advance(time.Minute)
				}
				want(t, "lowered to 2: until the fourth leaves", take(t, c, "k", Rule{2, rule.Window}), 13*time.Minute)
				want(t, "raised to 6", take(t, c, "k", Rule{6, rule.Window}), 0)
			})

			// The one of slice 43.
			t.Run("another rule", func(t *testing.T) {
				c, clk := setUp(t)
				hour := Rule{Limit: 20, Window: time.Hour}
				for range 20 {
					want(t, "within 20", take(t, c, "account", hour), 0)
				}
				clk.advance(time.Minute)
				want(t, "the 21st", take(t, c, "account", hour), 59*time.Minute)
			})

			// AC-LIM-01: the count and the record are one step.
			t.Run("concurrent requests", func(t *testing.T) {
				c, _ := setUp(t)
				for round := range 20 {
					want5(t, strings.Repeat("k", round+1), c, c)
				}
			})
		})
	}
}

// want5 sends 50 requests at once, spread over the counters, and checks that
// exactly five are accepted.
func want5(t *testing.T, key string, counters ...counter) {
	t.Helper()
	var accepted atomic.Int64
	var all sync.WaitGroup
	start := make(chan struct{})
	for i := range 50 {
		all.Go(func() {
			<-start
			if take(t, counters[i%len(counters)], key, rule) == 0 {
				accepted.Add(1)
			}
		})
	}
	close(start)
	all.Wait()
	if n := accepted.Load(); n != 5 {
		t.Errorf("accepted = %d, want 5", n)
	}
}

// AC-LIM-04: two instances with one Redis share the limit.
func TestTwoInstancesShareTheLimit(t *testing.T) {
	addr := testkit.RedisState(t).Addr
	one := &redisCounter{client: client(t, addr)}
	two := &redisCounter{client: client(t, addr)}
	for round := range 20 {
		want5(t, strings.Repeat("k", round+1), one, two)
	}

	// With the limiter itself, on the clock of Redis.
	a, b := New(one.client, time.Minute, 10, slog.New(slog.DiscardHandler)), New(two.client, time.Minute, 10, slog.New(slog.DiscardHandler))
	for i := range 5 {
		l := []*Limiter{a, b}[i%2]
		if _, ok := l.Allow(t.Context(), rule, "login", "192.0.2.1"); !ok {
			t.Errorf("request %d refused", i+1)
		}
	}
	for _, l := range []*Limiter{a, b} {
		if wait, ok := l.Allow(t.Context(), rule, "login", "192.0.2.1"); ok || wait <= 14*time.Minute || wait > rule.Window {
			t.Errorf("over the limit: allowed %t, wait %s", ok, wait)
		}
	}
	for scope, subject := range map[string]string{"signup": "192.0.2.1", "login": "192.0.2.2"} {
		if _, ok := a.Allow(t.Context(), rule, scope, subject); !ok {
			t.Errorf("%s %s is counted with another", scope, subject)
		}
	}
}

// The window in Redis is that of its own clock, and a key goes with it.
func TestClockAndExpirationOfRedis(t *testing.T) {
	state := testkit.RedisState(t)
	c := &redisCounter{client: client(t, state.Addr)}
	short := Rule{Limit: 2, Window: 2 * time.Second}
	take(t, c, "k", short)
	take(t, c, "k", short)
	wait := take(t, c, "k", short)
	if wait <= 0 || wait > short.Window {
		t.Fatalf("wait = %s", wait)
	}
	ttl, err := state.Client.PTTL(t.Context(), "k").Result()
	if err != nil || ttl <= 0 || ttl > short.Window {
		t.Errorf("PTTL = %s, %v", ttl, err)
	}
	if n, err := state.Client.LLen(t.Context(), "k").Result(); err != nil || n != 2 {
		t.Errorf("recorded = %d, %v, want 2", n, err)
	}
	// Waiting what was said is enough.
	time.Sleep(wait)
	want(t, "after the wait", take(t, c, "k", short), 0)
	time.Sleep(short.Window + 100*time.Millisecond)
	if n, err := state.Client.Exists(t.Context(), "k").Result(); err != nil || n != 0 {
		t.Errorf("the key stays after its window: %d, %v", n, err)
	}
}

// A counter in Redis holds no more times than the limit, however long its
// subject goes on.
func TestRedisKeepsNoMoreThanTheLimit(t *testing.T) {
	state := testkit.RedisState(t)
	clk := &clock{now: time.Now()}
	c := &redisCounter{client: client(t, state.Addr), now: clk.Now}
	for range 4 {
		for range 5 {
			want(t, "within the limit", take(t, c, "k", rule), 0)
		}
		clk.advance(rule.Window)
	}
	if n, err := state.Client.LLen(t.Context(), "k").Result(); err != nil || n != 5 {
		t.Errorf("recorded = %d, %v, want 5", n, err)
	}
}

// sentTimes collects the time that each script call gives to Redis.
type sentTimes struct {
	mu   sync.Mutex
	sent []any
}

func (*sentTimes) DialHook(next goredis.DialHook) goredis.DialHook { return next }

func (s *sentTimes) ProcessHook(next goredis.ProcessHook) goredis.ProcessHook {
	return func(ctx context.Context, cmd goredis.Cmder) error {
		if name := cmd.Name(); name == "eval" || name == "evalsha" {
			s.mu.Lock()
			s.sent = append(s.sent, cmd.Args()[len(cmd.Args())-1])
			s.mu.Unlock()
		}
		return next(ctx, cmd)
	}
}

func (*sentTimes) ProcessPipelineHook(next goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return next
}

// The limiter of an instance sends no time of its own: the window is that of
// the clock of Redis, the same for every instance.
func TestLimiterLeavesTheClockToRedis(t *testing.T) {
	c := client(t, testkit.RedisState(t).Addr)
	var times sentTimes
	c.AddHook(&times)
	l := New(c, time.Second, 10, slog.New(slog.DiscardHandler))
	l.Allow(t.Context(), rule, "login", "192.0.2.1")

	times.mu.Lock()
	defer times.mu.Unlock()
	if len(times.sent) == 0 {
		t.Fatal("no script was sent")
	}
	for _, sent := range times.sent {
		if sent != "" {
			t.Errorf("time sent to Redis = %v, want none", sent)
		}
	}
}

// A client that leaves does not move its request to memory, which would give it
// a second allowance.
func TestCanceledRequestCountsInRedis(t *testing.T) {
	state := testkit.RedisState(t)
	l := New(client(t, state.Addr), time.Second, 10, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, ok := l.Allow(ctx, rule, "login", "192.0.2.1"); !ok {
		t.Error("refused")
	}
	n, err := state.Client.LLen(t.Context(), "ratelimit:v1:login:192.0.2.1").Result()
	if err != nil || n != 1 {
		t.Errorf("recorded in Redis = %d, %v, want 1", n, err)
	}
}

// The counter discarded is the one whose last accepted request is the oldest,
// not the one created first.
func TestMemoryDiscardsTheLongestWithoutARequest(t *testing.T) {
	two := Rule{Limit: 2, Window: time.Hour}
	m := newMemory(3)
	for _, key := range []string{"first", "second", "third", "first", "fourth"} {
		want(t, key, take(t, m, key, two), 0)
	}
	if _, found := m.counters["first"]; !found {
		t.Error("the counter that accepted last but one was discarded")
	}
	if _, found := m.counters["second"]; found {
		t.Error("the counter longest without a request was kept")
	}
}

// The memory holds no more than its capacity, and discards the counter whose
// last accepted request is the oldest.
func TestMemoryCapacity(t *testing.T) {
	const capacity = 10_000
	one := Rule{Limit: 1, Window: time.Hour}
	m := newMemory(capacity)
	var all sync.WaitGroup
	for worker := range 8 {
		all.Go(func() {
			for i := range 5000 {
				take(t, m, "w"+string(rune('a'+worker))+"-"+strings.Repeat("i", i%7)+time.Duration(i).String(), one)
			}
		})
	}
	all.Wait()
	if len(m.counters) != capacity || m.order.Len() != capacity {
		t.Errorf("counters = %d, order = %d, want %d", len(m.counters), m.order.Len(), capacity)
	}

	m = newMemory(capacity)
	key := func(i int) string { return "k" + time.Duration(i).String() }
	for i := range capacity {
		want(t, "a new key", take(t, m, key(i), one), 0)
	}
	// Full: every key is still counted. A refusal does not renew a counter.
	for _, i := range []int{0, 1, capacity - 1} {
		if take(t, m, key(i), one) == 0 {
			t.Errorf("key %d was forgotten before the memory was over its capacity", i)
		}
	}
	take(t, m, key(capacity), one)
	if len(m.counters) != capacity {
		t.Errorf("counters = %d, want %d", len(m.counters), capacity)
	}
	if _, found := m.counters[key(0)]; found {
		t.Error("the oldest counter was kept")
	}
	for _, i := range []int{1, capacity - 1, capacity} {
		if take(t, m, key(i), one) == 0 {
			t.Errorf("key %d was discarded instead of the oldest", i)
		}
	}
}

type logs struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

const (
	subject   = "203.0.113.77"
	toMemory  = "rate limit counting in the memory of this instance"
	toShared  = "rate limit counting in redis-state again"
	callLimit = 50 * time.Millisecond
	// promptly is far above callLimit, for a machine under load, and far below
	// the limits of the client, 10 s.
	promptly = 2 * time.Second
)

// five checks that subject gets exactly five requests in scope, each answered
// promptly.
func five(t *testing.T, l *Limiter, scope string) {
	t.Helper()
	for i := range 6 {
		start := time.Now()
		wait, ok := l.Allow(t.Context(), rule, scope, subject)
		if elapsed := time.Since(start); elapsed > promptly {
			t.Errorf("%s: request %d took %s", scope, i+1, elapsed)
		}
		if ok != (i < 5) || !ok && (wait <= 0 || wait > rule.Window) {
			t.Errorf("%s: request %d: allowed %t, wait %s", scope, i+1, ok, wait)
		}
	}
}

// backToRedis waits for the limiter to count in Redis again, which it does by
// itself: a new scope each time, until its key is there.
func backToRedis(t *testing.T, l *Limiter, c *goredis.Client) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for i := 0; time.Now().Before(deadline); i++ {
		scope := "back" + time.Duration(i).String()
		l.Allow(t.Context(), rule, scope, subject)
		if n, err := c.Exists(t.Context(), "ratelimit:v1:"+scope+":"+subject).Result(); err == nil && n == 1 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the limiter did not go back to redis-state")
}

// AC-OPS-05 (partial): with redis-state stopped, paused, full or restarted,
// requests are still answered and limited, within the time of a call, and the
// limiter goes back to it by itself. No log holds the subject, the key or the
// address.
func TestOutagesOfRedisState(t *testing.T) {
	state := testkit.DedicatedRedisState(t)
	var out logs
	// The time of a call is callLimit only during an outage. Elsewhere Redis has
	// to answer, and a call that a busy machine holds past callLimit is counted
	// in memory.
	l := New(client(t, state.Addr), promptly, 100, slog.New(slog.NewJSONHandler(&out, nil)))
	now := &clock{now: time.Now()}
	l.state.now = now.Now
	// nextLine lets the next change of state be logged.
	nextLine := func() { now.advance(logEvery) }

	five(t, l, "healthy")
	if out.String() != "" {
		t.Errorf("log with a healthy Redis: %s", out.String())
	}

	check := func(name string, breakIt, mend func()) {
		t.Helper()
		nextLine()
		before := strings.Count(out.String(), toMemory)
		breakIt()
		l.timeout = callLimit
		five(t, l, name)
		if got := strings.Count(out.String(), toMemory) - before; got != 1 {
			t.Errorf("%s: %d lines about memory, want 1: %s", name, got, out.String())
		}
		l.timeout = promptly
		mend()
		nextLine()
		before = strings.Count(out.String(), toShared)
		backToRedis(t, l, state.Client)
		if got := strings.Count(out.String(), toShared) - before; got != 1 {
			t.Errorf("%s: %d lines about redis-state, want 1: %s", name, got, out.String())
		}
	}

	check("paused", func() { state.Pause(t) }, func() { state.Resume(t) })
	check("full",
		func() {
			if err := state.Client.ConfigSet(t.Context(), "maxmemory", "1").Err(); err != nil {
				t.Fatal(err)
			}
		},
		func() {
			// Nothing of the five was written.
			if n, err := state.Client.Exists(t.Context(), "ratelimit:v1:full:"+subject).Result(); err != nil || n != 0 {
				t.Errorf("a full Redis was written: %d, %v", n, err)
			}
			// A subject over its limit in Redis is counted in memory too: a full
			// Redis is one that is down, also to refuse.
			if _, ok := l.Allow(t.Context(), rule, "healthy", subject); !ok {
				t.Error("a full redis-state still refused from its own count")
			}
			if err := state.Client.ConfigSet(t.Context(), "maxmemory", "512mb").Err(); err != nil {
				t.Fatal(err)
			}
		})
	check("stopped", func() { state.Stop(t) }, func() { state.Start(t) })

	// The append-only file kept the counts across the restart.
	if _, ok := l.Allow(t.Context(), rule, "healthy", subject); ok {
		t.Error("the count was lost in the restart")
	}
	// A script that Redis no longer has is sent again.
	if err := state.Client.ScriptFlush(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	nextLine()
	lines := strings.Count(out.String(), toMemory)
	five(t, l, "flushed")
	if n, err := state.Client.LLen(t.Context(), "ratelimit:v1:flushed:"+subject).Result(); err != nil || n != 5 {
		t.Errorf("after a script flush, redis-state holds %d, %v", n, err)
	}
	if strings.Count(out.String(), toMemory) != lines {
		t.Errorf("a script flush fell back to memory: %s", out.String())
	}

	for _, secret := range []string{subject, "ratelimit:", state.Addr, "127.0.0.1"} {
		if strings.Contains(out.String(), secret) {
			t.Errorf("the log holds %q: %s", secret, out.String())
		}
	}
}

// A Redis that changes all the time does not fill the log, and the log catches
// up with where the counting is.
func TestLogIsBounded(t *testing.T) {
	var out logs
	now := &clock{now: time.Now()}
	s := state{logger: slog.New(slog.NewJSONHandler(&out, nil)), now: now.Now}
	lines := func() int { return strings.Count(out.String(), "\n") }

	for range 100 {
		s.observe(t.Context(), context.DeadlineExceeded)
		s.observe(t.Context(), nil)
	}
	if lines() != 1 {
		t.Fatalf("lines = %d, want 1: %s", lines(), out.String())
	}
	now.advance(logEvery - time.Microsecond)
	s.observe(t.Context(), nil)
	if lines() != 1 {
		t.Fatalf("lines = %d, want 1: %s", lines(), out.String())
	}
	now.advance(time.Microsecond)
	s.observe(t.Context(), nil)
	s.observe(t.Context(), nil)
	if lines() != 2 || !strings.Contains(out.String(), toShared) {
		t.Fatalf("log: %s", out.String())
	}
}
