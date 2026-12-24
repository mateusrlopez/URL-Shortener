package redirect_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
	"github.com/mateusrlopez/URL-Shortener/server/internal/redirect"
)

// calls watches the calls that the cache makes to Redis, and may change what
// they do.
type calls struct {
	gets, sets atomic.Int32
	// before runs ahead of each command. An error is the result of the command,
	// which then does not reach Redis.
	before atomic.Pointer[func(name string) error]
}

func watch(c cached) *calls {
	w := &calls{}
	c.client.AddHook(w)
	return w
}

func (w *calls) then(f func(name string) error) { w.before.Store(&f) }
func (w *calls) release()                       { w.before.Store(nil) }
func (w *calls) total() int32                   { return w.gets.Load() + w.sets.Load() }

func (w *calls) DialHook(next goredis.DialHook) goredis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) { return next(ctx, network, addr) }
}

func (w *calls) ProcessPipelineHook(next goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return next
}

func (w *calls) ProcessHook(next goredis.ProcessHook) goredis.ProcessHook {
	return func(ctx context.Context, cmd goredis.Cmder) error {
		switch cmd.Name() {
		case "get":
			w.gets.Add(1)
		case "set":
			w.sets.Add(1)
		default:
			return next(ctx, cmd)
		}
		if f := w.before.Load(); f != nil {
			if err := (*f)(cmd.Name()); err != nil {
				cmd.SetErr(err)
				return err
			}
		}
		return next(ctx, cmd)
	}
}

var errRedis = errors.New("redis failed")

func failing(string) error { return errRedis }

// sample is the value of one line of /metrics.
func (c cached) sample(t *testing.T, name string) int {
	t.Helper()
	rec := httptest.NewRecorder()
	c.metrics.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(body)) {
		if rest, ok := strings.CutPrefix(line, name+" "); ok {
			n, err := strconv.ParseFloat(strings.TrimSpace(rest), 64)
			if err != nil {
				t.Fatal(err)
			}
			return int(n)
		}
	}
	t.Fatalf("/metrics misses %s", name)
	return 0
}

const (
	stateSample    = "cache_circuit_breaker_state"
	openedSample   = `cache_circuit_breaker_transitions_total{state="open"}`
	probedSample   = `cache_circuit_breaker_transitions_total{state="half_open"}`
	closedSample   = `cache_circuit_breaker_transitions_total{state="closed"}`
	bypassedSample = "cache_bypasses_total"
	refusedSample  = "redirect_reads_refused_total"

	isClosed, isOpen = 0, 1
)

var found = resolver(func(context.Context) (links.Target, error) {
	return links.Target{Destination: "https://example.com/"}, nil
})

// frozen stops the clock of the breaker, and returns how to move it.
func (c cached) frozen() (advance func(time.Duration)) {
	start := time.Now()
	var elapsed atomic.Int64
	c.SetBreakerClock(func() time.Time { return start.Add(time.Duration(elapsed.Load())) })
	return func(d time.Duration) { elapsed.Add(int64(d)) }
}

// trip opens the breaker: each request makes a lookup and a write that fail.
func trip(t *testing.T, c cached, w *calls) {
	t.Helper()
	w.then(failing)
	for i := range 5 {
		if _, err := c.ResolveKey(t.Context(), "trip00"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	w.release()
	if got := c.sample(t, stateSample); got != isOpen {
		t.Fatalf("state = %d after 5 lookups and 5 writes that failed, want open", got)
	}
}

// atOnce resolves a key from n goroutines and fails on any error.
func atOnce(t *testing.T, c cached, n int, key string) {
	t.Helper()
	var group sync.WaitGroup
	for range n {
		group.Go(func() {
			if _, err := c.ResolveKey(t.Context(), key); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
}

// AC-OPS-01, AC-OPS-02: hundreds of requests at the opening, at the probe and
// at the closing. No call is made while open, and one probe is made.
func TestBreakerUnderConcurrency(t *testing.T) {
	t.Parallel()
	server := testkit.RedisCache(t)
	c := newCache(t, found, server.Addr, patient)
	w, advance := watch(c), c.frozen()
	const many = 300

	w.then(failing)
	atOnce(t, c, many, "opening")
	if state, opened := c.sample(t, stateSample), c.sample(t, openedSample); state != isOpen || opened != 1 {
		t.Fatalf("state = %d, opened %d times, want open once", state, opened)
	}
	w.release()

	before, bypassed, lookups := w.total(), c.sample(t, bypassedSample), c.counts(t).lookups()
	atOnce(t, c, many, "bypass0")
	if n := w.total() - before; n != 0 {
		t.Errorf("%d calls while open", n)
	}
	if n := c.sample(t, bypassedSample) - bypassed; n != many {
		t.Errorf("%d bypasses, want %d", n, many)
	}
	if got := c.counts(t); got.lookups() != lookups {
		t.Errorf("a bypass counted as a lookup: %+v", got)
	}

	// The probe, held until every other request has finished.
	advance(time.Second)
	probing, release := make(chan struct{}), make(chan struct{})
	var held atomic.Bool
	w.then(func(string) error {
		if held.CompareAndSwap(false, true) {
			close(probing)
			<-release
		}
		return nil
	})
	gets, sets := w.gets.Load(), w.sets.Load()
	probe := resolving(t.Context(), c.ResolveKey, "probe01")
	await(t, probing, 1)
	atOnce(t, c, many, "during1")
	if g, s := w.gets.Load()-gets, w.sets.Load()-sets; g != 1 || s != 0 {
		t.Errorf("%d lookups and %d writes during the probe, want the probe alone", g, s)
	}
	close(release)
	if got := <-probe; got.err != nil {
		t.Fatal(got.err)
	}
	if state := c.sample(t, stateSample); state != isClosed {
		t.Fatalf("state = %d after a good probe", state)
	}
	// The request that probed wrote as usual.
	if n := w.sets.Load() - sets; n != 1 {
		t.Errorf("%d writes after the probe, want 1", n)
	}

	hits := c.counts(t).hits
	atOnce(t, c, many, "probe01")
	if n := c.counts(t).hits - hits; n != many {
		t.Errorf("%d hits after closing, want %d", n, many)
	}
	if probed, closed := c.sample(t, probedSample), c.sample(t, closedSample); probed != 1 || closed != 1 {
		t.Errorf("%d probes and %d closings", probed, closed)
	}
}

// Failed writes count too: lookups that succeed before them do not save the
// breaker from a run of failed writes.
func TestFailedWritesOpenTheBreaker(t *testing.T) {
	t.Parallel()
	server := testkit.RedisCache(t)
	entered, release := make(chan struct{}, 10), make(chan struct{})
	c := newCache(t, resolver(func(context.Context) (links.Target, error) {
		entered <- struct{}{}
		<-release
		return links.Target{Destination: "https://example.com/"}, nil
	}), server.Addr, patient)
	w := watch(c)
	w.then(func(name string) error {
		if name == "set" {
			return errRedis
		}
		return nil
	})

	var results []<-chan result
	for i := range 10 {
		results = append(results, resolving(t.Context(), c.ResolveKey, "writes"+strconv.Itoa(i)))
	}
	await(t, entered, 10)
	close(release)
	for _, ch := range results {
		if got := <-ch; got.err != nil {
			t.Fatal(got.err)
		}
	}
	if state := c.sample(t, stateSample); state != isOpen {
		t.Errorf("state = %d after 10 failed writes, want open", state)
	}
}

// The configured pause is the one that applies.
func TestBreakerPauseIsConfigured(t *testing.T) {
	t.Parallel()
	protection := defaults
	protection.BreakerPause = time.Minute
	c := newProtected(t, found, testkit.RedisCache(t).Addr, patient, protection)
	w, advance := watch(c), c.frozen()
	trip(t, c, w)

	advance(time.Minute - time.Nanosecond)
	if _, err := c.ResolveKey(t.Context(), "waiting"); err != nil {
		t.Fatal(err)
	}
	if n := c.sample(t, probedSample); n != 0 {
		t.Fatalf("probed %d times before the pause ended", n)
	}
	advance(time.Nanosecond)
	if _, err := c.ResolveKey(t.Context(), "probing"); err != nil {
		t.Fatal(err)
	}
	if n := c.sample(t, probedSample); n != 1 {
		t.Errorf("%d probes after the pause, want 1", n)
	}
}

// Many failed calls write one line, and the next one, 10 s later, says how many
// were left out.
func TestRedisFailuresAreReportedAtABoundedRate(t *testing.T) {
	t.Parallel()
	unbroken := defaults
	unbroken.BreakerFailures = 1000
	c := newProtected(t, found, "127.0.0.1:1", patient, unbroken)

	// Each request makes a lookup and a write.
	const requests = 100
	atOnce(t, c, requests, "downkey")
	calls := c.counts(t).errors + c.counts(t).writeFailures
	first := c.logs.String()
	if strings.Count(first, "\n") != 1 || !strings.Contains(first, `"level":"WARN","msg":"redis-cache call failed"`) ||
		!strings.Contains(first, `"cause":"dial: connect: connection refused"`) || !strings.Contains(first, `"omitted":0`) {
		t.Fatalf("after %d failed calls:\n%s", calls, first)
	}
	c.AgeRedisReport()
	if _, err := c.ResolveKey(t.Context(), "downkey"); err != nil {
		t.Fatal(err)
	}
	second := strings.TrimPrefix(c.logs.String(), first)
	if strings.Count(second, "\n") != 1 || !strings.Contains(second, `"omitted":`+strconv.Itoa(calls-1)) {
		t.Errorf("10 s later, after %d failed calls:\n%s", calls, second)
	}
}

// redisReply is an error reply of Redis.
type redisReply string

func (r redisReply) Error() string { return string(r) }
func (redisReply) RedisError()     {}

// The line about a failed lookup or write never carries the key, the alias, the
// destination or an address, whatever the error says.
func TestRedisFailureLineCarriesNoData(t *testing.T) {
	t.Parallel()
	const quoted = "'link:v1:key:secret1' 'https://example.com/secret' 10.1.2.3"
	for name, test := range map[string]struct {
		err   error
		cause string
	}{
		"error reply":      {redisReply("ERR unknown command, with args beginning with: " + quoted), "error reply ERR"},
		"reply code":       {redisReply("NOAUTH Authentication required."), "error reply NOAUTH"},
		"reply of no code": {redisReply(quoted), "error reply"},
		"unreadable reply": {errors.New("redis: can't parse reply=" + quoted), "other error (*errors.errorString)"},
		"network": {&net.OpError{
			Op: "read", Net: "tcp", Source: &net.TCPAddr{IP: net.IPv4(10, 1, 2, 3), Port: 5},
			Err: errors.New(quoted),
		}, "read failed"},
		"name server": {&net.DNSError{Err: quoted, Name: "secret1", Server: "10.1.2.3:53"}, "DNS lookup failed"},
	} {
		for _, call := range []string{"get", "set"} {
			c := newCache(t, found, testkit.RedisCache(t).Addr, patient)
			watch(c).then(func(command string) error {
				if command == call {
					return test.err
				}
				return nil
			})
			if _, err := c.ResolveKey(t.Context(), "secret1"); err != nil {
				t.Fatal(err)
			}
			line := c.logs.String()
			if strings.Count(line, "\n") != 1 || !strings.Contains(line, `"call":"`+call+`","cause":"`+test.cause+`"`) {
				t.Errorf("%s, %s: log = %q", name, call, line)
			}
			for _, secret := range []string{"secret", "example.com", "link:v1", "10.1.2.3"} {
				if strings.Contains(line, secret) {
					t.Errorf("%s, %s: the line has %q: %s", name, call, secret, line)
				}
			}
		}
	}
}

// What is not a failure of Redis is not reported: its answers, and a call that
// the deadline of its own request cut short.
func TestWhatIsNotAFailureIsNotReported(t *testing.T) {
	t.Parallel()
	server := testkit.DedicatedRedisCache(t)
	c := newCache(t, found, server.Addr, 20*time.Second)
	// A miss, a write and a hit, and then a key of the wrong type.
	for range 2 {
		if _, err := c.ResolveKey(t.Context(), "healthy"); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.Client.HSet(t.Context(), "link:v1:key:wrongly", "a", "b").Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ResolveKey(t.Context(), "wrongly"); err != nil {
		t.Fatal(err)
	}

	server.Pause(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, _ = c.ResolveKey(ctx, "cutshrt")
	if got := c.counts(t); got.errors != 1 {
		t.Fatalf("counts = %+v, want the cut lookup", got)
	}
	if logs := c.logs.String(); logs != "" {
		t.Errorf("log:\n%s", logs)
	}
}

// A request that bypassed Redis and ends its read after the pause does not
// probe with its write: the lookup of the next request does, and that request
// then writes as usual.
func TestWriteIsNeverTheProbe(t *testing.T) {
	t.Parallel()
	server := testkit.RedisCache(t)
	var advance func(time.Duration)
	var pass atomic.Bool
	c := newCache(t, resolver(func(context.Context) (links.Target, error) {
		if pass.Load() {
			advance(time.Second)
		}
		return links.Target{Destination: "https://example.com/"}, nil
	}), server.Addr, patient)
	w := watch(c)
	advance = c.frozen()
	trip(t, c, w)

	// The pause ends while this request, which bypassed, is reading.
	pass.Store(true)
	before := w.total()
	if _, err := c.ResolveKey(t.Context(), "bypass0"); err != nil {
		t.Fatal(err)
	}
	if n, state := w.total()-before, c.sample(t, stateSample); n != 0 || state != isOpen {
		t.Errorf("%d calls, state %d: the write probed", n, state)
	}
	pass.Store(false)
	if _, err := c.ResolveKey(t.Context(), "after01"); err != nil {
		t.Fatal(err)
	}
	if gets, state := w.total()-before, c.sample(t, stateSample); gets != 2 || state != isClosed {
		t.Errorf("%d calls, state %d, want the lookup and the write of the next request", gets, state)
	}
}

// The probe is settled whatever happens to its request.
func TestProbeNeverSticks(t *testing.T) {
	t.Parallel()

	t.Run("client leaves", func(t *testing.T) {
		t.Parallel()
		c := newCache(t, found, testkit.RedisCache(t).Addr, patient)
		w, advance := watch(c), c.frozen()
		trip(t, c, w)
		advance(time.Second)

		probing, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		w.then(func(string) error {
			once.Do(func() { close(probing); <-release })
			return nil
		})
		ctx, leave := context.WithCancel(t.Context())
		probe := resolving(ctx, c.ResolveKey, "leaving")
		await(t, probing, 1)
		leave()
		close(release)
		<-probe
		if state := c.sample(t, stateSample); state != isClosed {
			t.Errorf("state = %d, want the probe to have closed it", state)
		}
	})

	t.Run("panic", func(t *testing.T) {
		t.Parallel()
		c := newCache(t, found, testkit.RedisCache(t).Addr, patient)
		w, advance := watch(c), c.frozen()
		trip(t, c, w)
		advance(time.Second)

		w.then(func(string) error { panic("probe") })
		func() {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			_, _ = c.ResolveKey(t.Context(), "panics1")
		}()
		w.release()
		if state := c.sample(t, stateSample); state != isOpen {
			t.Fatalf("state = %d after a probe that panicked, want open", state)
		}
		advance(time.Second)
		if _, err := c.ResolveKey(t.Context(), "after01"); err != nil {
			t.Fatal(err)
		}
		if state := c.sample(t, stateSample); state != isClosed {
			t.Errorf("state = %d, want the next probe to close it", state)
		}
	})

	// The deadline of the request cuts the probe short before the limit of
	// Redis does: that says nothing about Redis, and the next request probes.
	t.Run("request near its deadline", func(t *testing.T) {
		t.Parallel()
		server := testkit.DedicatedRedisCache(t)
		const redisLimit = 20 * time.Second
		c := newCache(t, found, server.Addr, redisLimit)
		w, advance := watch(c), c.frozen()
		trip(t, c, w)
		advance(time.Second)

		server.Pause(t)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		_, _ = c.ResolveKey(ctx, "cutshrt")
		server.Resume(t)
		if state := c.sample(t, stateSample); state != isOpen {
			t.Fatalf("state = %d, want open", state)
		}
		// No time passed: the pause is still over.
		if _, err := c.ResolveKey(t.Context(), "after01"); err != nil {
			t.Fatal(err)
		}
		if state := c.sample(t, stateSample); state != isClosed {
			t.Errorf("state = %d, want the next request to probe and close it", state)
		}
	})
}

// AC-OPS-01, AC-OPS-02: with Redis stopped, or connected and silent, links keep
// redirecting. Once open, requests no longer pay the 50 ms and no call reaches
// Redis but the probes. When it returns, hits resume with no restart.
func TestOutageAndRecovery(t *testing.T) {
	for name, outage := range map[string]func(testkit.DedicatedRedis) (down, up func(*testing.T)){
		"paused": func(s testkit.DedicatedRedis) (func(*testing.T), func(*testing.T)) {
			return func(t *testing.T) { s.Pause(t) }, func(t *testing.T) { s.Resume(t) }
		},
		"stopped": func(s testkit.DedicatedRedis) (func(*testing.T), func(*testing.T)) {
			return func(t *testing.T) { s.Stop(t) }, func(t *testing.T) { s.Start(t) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			db, server := testkit.Postgres(t), testkit.DedicatedRedisCache(t)
			linkstest.Insert(t, db.Pool, linkstest.Link{Key: "outage1"})
			c := newCache(t, links.NewStore(redirectPool(t, db.DSN, 4)), server.Addr, standard)
			w := watch(c)
			s := serve(t, c, time.Now)
			down, up := outage(server)
			s.expect(t, "/outage1", http.StatusFound, "https://example.com/")

			down(t)
			// Enough to fill the pool and make go-redis back off from dialing.
			atOnce(t, c, 200, "outage1")
			if state := c.sample(t, stateSample); state == isClosed {
				t.Fatalf("state = %d with Redis %s", state, name)
			}

			before, probes := w.total(), c.sample(t, probedSample)
			var took []time.Duration
			started := time.Now()
			for time.Since(started) < 3*time.Second {
				sent := time.Now()
				if got := s.do(t, http.MethodGet, "/outage1"); got.status != http.StatusFound {
					t.Fatalf("status = %d, want 302", got.status)
				}
				took = append(took, time.Since(sent))
				time.Sleep(10 * time.Millisecond)
			}
			slices.Sort(took)
			if median := took[len(took)/2]; median >= standard {
				t.Errorf("median = %s with the breaker open, want under the Redis limit", median)
			}
			if made, probed := int(w.total()-before), c.sample(t, probedSample)-probes; made > probed || probed > 4 {
				t.Errorf("%d calls and %d probes in 3 s of %d requests", made, probed, len(took))
			}

			up(t)
			returned, hits := time.Now(), c.counts(t).hits
			for c.counts(t).hits == hits {
				if time.Since(returned) > 30*time.Second {
					t.Fatal("no hit again")
				}
				if got := s.do(t, http.MethodGet, "/outage1"); got.status != http.StatusFound {
					t.Fatalf("status = %d, want 302", got.status)
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Logf("%s: first hit %s after Redis returned", name, time.Since(returned))
			if state := c.sample(t, stateSample); state != isClosed {
				t.Errorf("state = %d, want closed", state)
			}
		})
	}
}

// held is a Links whose reads wait until release.
type held struct {
	entered  chan struct{}
	released chan struct{}
	release  func()
	reads    atomic.Int32
}

func holdReads(t *testing.T) *held {
	t.Helper()
	h := &held{entered: make(chan struct{}, 1000), released: make(chan struct{})}
	h.release = sync.OnceFunc(func() { close(h.released) })
	t.Cleanup(h.release)
	return h
}

func (h *held) read() (links.Target, error) {
	h.reads.Add(1)
	h.entered <- struct{}{}
	<-h.released
	return links.Target{Destination: "https://example.com/"}, nil
}

func (h *held) ResolveKey(context.Context, string) (links.Target, error)   { return h.read() }
func (h *held) ResolveAlias(context.Context, string) (links.Target, error) { return h.read() }

func limited(n int) func(*testing.T, redirect.Links, string) cached {
	return func(t *testing.T, next redirect.Links, addr string) cached {
		t.Helper()
		protection := defaults
		protection.ReadLimit = n
		return newProtected(t, next, addr, patient, protection)
	}
}

// AC-OPS-01: exactly the reads over the limit are refused, at once, and the
// places come back. Without Redis, and with it.
func TestReadLimit(t *testing.T) {
	t.Parallel()
	for name, address := range map[string]func(*testing.T) string{
		"with the cache":    func(t *testing.T) string { return testkit.RedisCache(t).Addr },
		"without the cache": func(*testing.T) string { return "127.0.0.1:1" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const limit, excess = 5, 20
			h := holdReads(t)
			c := limited(limit)(t, h, address(t))
			s := serve(t, c, time.Now)

			var running []<-chan result
			for i := range limit {
				running = append(running, resolving(t.Context(), c.ResolveKey, "limit0"+strconv.Itoa(i)))
			}
			await(t, h.entered, limit)
			for i := range excess {
				started := time.Now()
				s.expect503(t, "/over0"+strconv.Itoa(10+i))
				// The held reads end only when released, so an answer at all
				// shows that there was no queue.
				if took := time.Since(started); took >= time.Second {
					t.Errorf("refused after %s", took)
				}
			}
			// expect503 sends one request for each.
			if n := c.sample(t, refusedSample); n != excess {
				t.Errorf("%d reads refused, want %d", n, excess)
			}
			if n := h.reads.Load(); n != limit {
				t.Errorf("%d reads ran, want %d", n, limit)
			}
			// Impossible addresses take no place, and are not refused.
			s.expect(t, "/no", http.StatusNotFound, notFound)
			h.release()
			for _, ch := range running {
				if got := <-ch; got.err != nil {
					t.Error(got.err)
				}
			}
			// Nothing about a refusal is kept, and every place is back.
			for i := range limit * 3 {
				s.expect(t, "/over0"+strconv.Itoa(10+i), http.StatusFound, "https://example.com/")
			}
			// A refusal is counted, not logged.
			if logs := s.logs.String(); strings.Contains(logs, "link not resolved") {
				t.Errorf("a refused read was logged:\n%s", logs)
			}
		})
	}
}

// Requests for one link take one place, and it is held until the read ends,
// also when nobody waits for it anymore.
func TestReadLimitCountsReads(t *testing.T) {
	t.Parallel()
	h := holdReads(t)
	c := limited(1)(t, h, testkit.RedisCache(t).Addr)
	waiting := c.waiters()

	ctx, leave := context.WithCancel(t.Context())
	var results []<-chan result
	for range 50 {
		results = append(results, resolving(ctx, c.ResolveKey, "popular"))
	}
	await(t, waiting, 50)
	await(t, h.entered, 1)
	leave()
	for _, ch := range results {
		if got := <-ch; !errors.Is(got.err, context.Canceled) {
			t.Errorf("got %v", got.err)
		}
	}
	if _, err := c.ResolveKey(t.Context(), "another"); !errors.Is(err, redirect.ErrReadLimit) {
		t.Errorf("with every client gone: %v, want the place still held", err)
	}
	// Requests for one link share a refusal, and one for the link being read
	// shares that read.
	joined := resolving(t.Context(), c.ResolveKey, "popular")
	await(t, waiting, 2)
	h.release()
	if got := <-joined; got.err != nil {
		t.Errorf("joining the running read: %v", got.err)
	}
	if _, err := c.ResolveKey(t.Context(), "another"); err != nil {
		t.Errorf("after the read ended: %v", err)
	}
}

// A read that fails or panics returns its place.
func TestReadLimitPlaceReturns(t *testing.T) {
	t.Parallel()
	var reads atomic.Int32
	c := limited(1)(t, resolver(func(ctx context.Context) (links.Target, error) {
		switch reads.Add(1) {
		case 1:
			panic("read")
		case 2:
			return links.Target{}, errors.New("the database failed")
		case 3:
			<-ctx.Done()
			return links.Target{}, ctx.Err()
		}
		return links.Target{Destination: "https://example.com/"}, nil
	}), testkit.RedisCache(t).Addr)

	for i := range 4 {
		_, err := c.ResolveKey(t.Context(), "returns")
		if errors.Is(err, redirect.ErrReadLimit) || (i < 3) == (err == nil) {
			t.Errorf("read %d: %v", i+1, err)
		}
	}
}

// A full limit does not affect links that are cached.
func TestReadLimitDoesNotAffectHits(t *testing.T) {
	t.Parallel()
	c := limited(1)(t, found, testkit.RedisCache(t).Addr)
	if _, err := c.ResolveKey(t.Context(), "cached1"); err != nil {
		t.Fatal(err)
	}
	c.TakePlace()
	if _, err := c.ResolveKey(t.Context(), "cached1"); err != nil {
		t.Errorf("a hit with the limit full: %v", err)
	}
	if _, err := c.ResolveKey(t.Context(), "uncache"); !errors.Is(err, redirect.ErrReadLimit) {
		t.Errorf("a miss with the limit full: %v", err)
	}
}

// AC-RED-09: a request whose joined "not found" does not count, and whose own
// read is then refused, gets 503 and not 404.
func TestJoinedNotFoundWithTheLimitFull(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	c := limited(1)(t, resolver(func(context.Context) (links.Target, error) {
		close(entered)
		<-release
		return links.Target{}, links.ErrNotFound
	}), testkit.RedisCache(t).Addr)
	// The limit fills up as the second read starts: its start time is the
	// second that is taken.
	var starts atomic.Int32
	c.SetClock(func() time.Time {
		if starts.Add(1) == 2 {
			c.TakePlace()
		}
		return time.Now()
	})
	waiting := c.waiters()
	s := serve(t, c, time.Now)

	first := make(chan response, 1)
	go func() { first <- s.do(t, http.MethodGet, "/racing1") }()
	await(t, entered, 1)
	second := make(chan response, 1)
	go func() { second <- s.do(t, http.MethodGet, "/racing1") }()
	await(t, waiting, 2)
	close(release)

	if got := <-first; got.status != http.StatusNotFound {
		t.Errorf("the request from before: %d, want 404", got.status)
	}
	if got := <-second; got.status != http.StatusServiceUnavailable {
		t.Errorf("the request that joined: %d, want 503", got.status)
	}
}

// AC-OPS-01, AC-OPS-03: with PostgreSQL silent and no cache, the excess gets
// 503 at once and the others before NGINX gives up. The cause is logged once,
// and each failed request writes only its own line.
func TestReadLimitWithDatabaseSilent(t *testing.T) {
	t.Parallel()
	db := testkit.DedicatedPostgres(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "quiet00"})
	const limit, requests = 5, 50
	c := limited(limit)(t, links.NewStore(redirectPool(t, db.DSN, 2)), "127.0.0.1:1")
	s := serve(t, c, time.Now)
	db.Pause(t)

	took := make(chan time.Duration, requests)
	var group sync.WaitGroup
	for i := range requests {
		group.Go(func() {
			started := time.Now()
			s.expect503(t, "/quiet"+strconv.Itoa(10+i))
			took <- time.Since(started)
		})
	}
	group.Wait()
	close(took)
	// A read holds its place for at least the time limit of the pool.
	slow := 0
	for d := range took {
		if d >= 500*time.Millisecond {
			slow++
		}
	}
	// HEAD is not sent by expect503, so each request is one read or one refusal.
	refused := c.sample(t, refusedSample)
	if refused != requests-limit || slow != limit {
		t.Errorf("%d refused and %d waited, want %d and %d", refused, slow, requests-limit, limit)
	}

	// Redis is down too, and its cause does not hide that of the database.
	if got := c.logs.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, `"msg":"redis-cache call failed"`) {
		t.Errorf("want one line about Redis:\n%s", got)
	}

	logs := s.logs.String()
	if n := strings.Count(logs, `"msg":"link not resolved"`); n != 1 {
		t.Errorf("%d lines with the cause, want 1:\n%s", n, logs)
	}
	if n := strings.Count(logs, `"msg":"request"`); n != requests {
		t.Errorf("%d request lines, want %d", n, requests)
	}
	if n := strings.Count(logs, "\n"); n != requests+1 {
		t.Errorf("%d lines in all, want %d", n, requests+1)
	}
}
