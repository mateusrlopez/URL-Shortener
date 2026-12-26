package ingest_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/ingest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/stream"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/redis"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// limit is the time of one publishing call, as configured by default.
const limit = 500 * time.Millisecond

type counts struct {
	accepted, bufferFull, bufferClosed, shutdown int
	published, streamFull, failed                int
}

type metrics struct {
	mu sync.Mutex
	c  counts
}

func (m *metrics) add(field *int, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	*field += n
}

func (m *metrics) EventAccepted()                    { m.add(&m.c.accepted, 1) }
func (m *metrics) EventsDroppedBufferFull(n int)     { m.add(&m.c.bufferFull, n) }
func (m *metrics) EventsDroppedBufferClosed(n int)   { m.add(&m.c.bufferClosed, n) }
func (m *metrics) EventsDroppedBufferShutdown(n int) { m.add(&m.c.shutdown, n) }
func (m *metrics) EventsPublished(n int)             { m.add(&m.c.published, n) }
func (m *metrics) EventsDroppedStreamFull(n int)     { m.add(&m.c.streamFull, n) }
func (m *metrics) EventsDroppedStreamFailed(n int)   { m.add(&m.c.failed, n) }
func (m *metrics) read() counts {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.c
}

// settled waits until every accepted event has an end.
func (m *metrics) settled(t *testing.T) counts {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
		c := m.read()
		if c.published+c.streamFull+c.failed+c.shutdown == c.accepted {
			return c
		}
		if time.Now().After(deadline) {
			t.Fatalf("events not settled: %+v", c)
		}
	}
}

type logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

type publisher struct {
	*ingest.Publisher
	m    *metrics
	logs *logs
}

// start runs a publisher with the client of the server.
func start(t *testing.T, addr string, cfg config.Ingest) publisher {
	t.Helper()
	client := redis.NewClient(config.Redis{Addr: addr, PoolSize: 4, Timeout: limit})
	m, out := &metrics{}, &logs{}
	p := ingest.New(t.Context(), client, limit, cfg, m, slog.New(slog.NewJSONHandler(out, nil)))
	t.Cleanup(func() {
		p.Close(context.Background())
		_ = client.Close()
	})
	return publisher{p, m, out}
}

// settings publishes batches of 10, without delay worth noticing.
func settings() config.Ingest {
	return config.Ingest{BufferSize: 10_000, BatchSize: 10, BatchWait: 5 * time.Millisecond, StreamCap: 100_000}
}

const (
	secretReferrer = "https://secret-referrer.example/"
	secretAgent    = "secret-agent"
	secretIP       = "192.0.2.77"
)

func (p publisher) record(n int) {
	for range n {
		p.Record(links.ID{1}, secretReferrer, secretAgent, secretIP)
	}
}

func length(t *testing.T, client *goredis.Client) int {
	t.Helper()
	n, err := client.XLen(t.Context(), stream.Key).Result()
	if err != nil {
		t.Fatal(err)
	}
	return int(n)
}

// bySize publishes batches of 10 only when full, for the tests that count the
// calls or what one holds: with a short wait, a slow machine splits them.
func bySize() config.Ingest {
	cfg := settings()
	cfg.BatchWait = time.Hour
	return cfg
}

// evals is how many scripts the server has run or refused.
func evals(t *testing.T, client *goredis.Client) string {
	t.Helper()
	info, err := client.Info(t.Context(), "commandstats").Result()
	if err != nil {
		t.Fatal(err)
	}
	_, after, _ := strings.Cut(info, "cmdstat_eval:calls=")
	calls, _, _ := strings.Cut(after, ",")
	return calls
}

// AC-EVT-01: each visit is one entry of the stream, with what was recorded.
func TestPublishes(t *testing.T) {
	server := testkit.RedisState(t)
	p := start(t, server.Addr, settings())
	before := time.Now().Truncate(time.Microsecond)
	p.record(25)
	c := p.m.settled(t)
	if c != (counts{accepted: 25, published: 25}) {
		t.Errorf("counts = %+v", c)
	}
	messages, err := server.Client.XRange(t.Context(), stream.Key, "-", "+").Result()
	if err != nil || len(messages) != 25 {
		t.Fatalf("XRANGE = %d entries, %v", len(messages), err)
	}
	ids := map[[16]byte]bool{}
	for _, message := range messages {
		event, err := stream.Decode(message.Values)
		if err != nil {
			t.Fatal(err)
		}
		ids[event.ID] = true
		if event.LinkID != (links.ID{1}) || event.Referrer != secretReferrer || event.UserAgent != secretAgent ||
			event.IP.String() != secretIP || event.At.Before(before) || event.At.After(time.Now()) {
			t.Fatalf("event = %+v", event)
		}
	}
	if len(ids) != 25 {
		t.Errorf("%d distinct IDs, want 25", len(ids))
	}
}

// A batch is published when it is full, without waiting for its age, and a
// batch that never fills is published when it is old enough.
func TestBatchBySizeAndByAge(t *testing.T) {
	server := testkit.RedisState(t)
	cfg := settings()
	cfg.BatchWait = time.Hour
	bySize := start(t, server.Addr, cfg)
	bySize.record(25)
	for deadline := time.Now().Add(10 * time.Second); length(t, server.Client) < 20; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("full batches were not published")
		}
	}
	if got, calls := length(t, server.Client), evals(t, server.Client); got != 20 || calls != "2" {
		t.Errorf("length = %d in %s calls, want 20 in 2", got, calls)
	}

	cfg.BatchSize, cfg.BatchWait = 1000, 50*time.Millisecond
	byAge := start(t, server.Addr, cfg)
	byAge.record(3)
	if c := byAge.m.settled(t); c.published != 3 {
		t.Errorf("counts = %+v", c)
	}
}

// AC-EVT-07, AC-EVT-06: at the cap, the part of a batch that fits is added and
// the rest is rejected and counted; nothing already there is trimmed.
func TestStreamAtItsCap(t *testing.T) {
	server := testkit.RedisState(t)
	cfg := settings()
	cfg.StreamCap, cfg.BatchSize, cfg.BatchWait = 15, 10, 100*time.Millisecond
	p := start(t, server.Addr, cfg)

	p.record(10)
	p.m.settled(t)
	first, err := server.Client.XRange(t.Context(), stream.Key, "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	p.record(10)
	if c := p.m.settled(t); c != (counts{accepted: 20, published: 15, streamFull: 5}) {
		t.Errorf("batch in part: counts = %+v", c)
	}
	p.record(7)
	if c := p.m.settled(t); c != (counts{accepted: 27, published: 15, streamFull: 12}) {
		t.Errorf("full: counts = %+v", c)
	}
	all, err := server.Client.XRange(t.Context(), stream.Key, "-", "+").Result()
	if err != nil || len(all) != 15 || all[0].ID != first[0].ID {
		t.Errorf("%d entries, %v; want the 15 first ones", len(all), err)
	}
}

// AC-EVT-07: two instances that publish at once never take the stream over the
// cap, and every rejected event is counted.
func TestTwoPublishersNearTheCap(t *testing.T) {
	server := testkit.RedisState(t)
	cfg := settings()
	cfg.StreamCap, cfg.BatchSize = 2000, 7
	first, second := start(t, server.Addr, cfg), start(t, server.Addr, cfg)

	stop, over := make(chan struct{}), make(chan int64, 1)
	go func() {
		var highest int64
		for {
			highest = max(highest, server.Client.XLen(context.Background(), stream.Key).Val())
			select {
			case <-stop:
				over <- highest
				return
			default:
			}
		}
	}()
	var wg sync.WaitGroup
	for _, p := range []publisher{first, second} {
		wg.Go(func() { p.record(3000) })
	}
	wg.Wait()
	a, b := first.m.settled(t), second.m.settled(t)
	close(stop)

	if highest := <-over; highest > 2000 || length(t, server.Client) != 2000 {
		t.Errorf("highest length = %d, final = %d, cap 2000", highest, length(t, server.Client))
	}
	if a.published+b.published != 2000 || a.streamFull+b.streamFull != 4000 || a.failed+b.failed != 0 {
		t.Errorf("counts = %+v and %+v", a, b)
	}
}

// failedOnce checks that the failure was logged once, with its cause and with
// nothing of the events or of the server.
func failedOnce(t *testing.T, p publisher, addr, cause string) {
	t.Helper()
	// The line is written after the events are counted: wait for it.
	out := p.logs.String()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(out, "events not published") &&
		time.Now().Before(deadline); out = p.logs.String() {
		time.Sleep(time.Millisecond)
	}
	if strings.Count(out, "events not published") != 1 || !strings.Contains(out, cause) {
		t.Errorf("log = %s, want one line with %q", out, cause)
	}
	for _, secret := range []string{secretReferrer, secretAgent, secretIP, addr} {
		if strings.Contains(out, secret) {
			t.Errorf("log has %q: %s", secret, out)
		}
	}
}

// AC-OPS-04: with redis-state stopped, events are dropped and counted, and
// publishing goes on once it is back, without a restart. The restart also loses
// the scripts of the server.
func TestRedisStopped(t *testing.T) {
	server := testkit.DedicatedRedisState(t)
	p := start(t, server.Addr, settings())
	p.record(10)
	p.m.settled(t)

	server.Stop(t)
	began := time.Now()
	p.record(35)
	if took := time.Since(began); took > limit {
		t.Errorf("recording took %s", took)
	}
	if c := p.m.settled(t); c.published != 10 || c.failed != 35 || c.accepted != 45 {
		t.Errorf("stopped: counts = %+v", c)
	}
	failedOnce(t, p, server.Addr, "cause")

	server.Start(t)
	// After many failed dials, go-redis tries again only once a second, and
	// refuses the calls in between.
	for deadline := time.Now().Add(10 * time.Second); p.m.read().published == 10; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("nothing published after the restart: %+v", p.m.read())
		}
		p.record(1)
		p.m.settled(t)
	}
	before := p.m.read()
	p.record(20)
	c := p.m.settled(t)
	if c.published != before.published+20 || c.failed != before.failed {
		t.Errorf("started: counts = %+v, before %+v", c, before)
	}
	// The append-only file kept the first ones.
	if got := length(t, server.Client); got != c.published {
		t.Errorf("length = %d, want %d", got, c.published)
	}
}

// AC-OPS-04: a paused redis-state costs one limit for each batch. The batch is
// counted as dropped and never sent again, although it may have been stored.
// A full buffer drops and counts, and recording never waits for any of it.
func TestRedisPaused(t *testing.T) {
	server := testkit.DedicatedRedisState(t)
	cfg := bySize()
	cfg.BufferSize = 50
	p := start(t, server.Addr, cfg)
	p.record(10)
	p.m.settled(t)

	server.Pause(t)
	p.record(10)
	// The batch is out of the buffer, and in a call that nothing answers.
	time.Sleep(50 * time.Millisecond)
	began := time.Now()
	p.record(1000)
	if took := time.Since(began); took > limit/2 {
		t.Errorf("recording 1,000 events took %s", took)
	}
	c := p.m.read()
	if c.accepted != 70 || c.bufferFull != 950 {
		t.Errorf("full buffer: counts = %+v, want 70 accepted and 950 dropped", c)
	}
	c = p.m.settled(t)
	if c.published != 10 || c.failed != 60 {
		t.Errorf("paused: counts = %+v", c)
	}
	failedOnce(t, p, server.Addr, "timeout")

	server.Resume(t)
	// Each batch was sent at most once: the stream can hold what timed out,
	// but no event twice.
	messages, err := server.Client.XRange(t.Context(), stream.Key, "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	ids := map[any]bool{}
	for _, message := range messages {
		ids[message.Values["id"]] = true
	}
	if len(ids) != len(messages) || len(messages) > 70 {
		t.Errorf("%d entries with %d IDs", len(messages), len(ids))
	}
}

// AC-EVT-06, AC-OPS-04: past its memory limit, redis-state refuses the whole
// batch, which is counted, once.
func TestRedisOutOfMemory(t *testing.T) {
	server := testkit.DedicatedRedisState(t)
	p := start(t, server.Addr, bySize())
	p.record(10)
	p.m.settled(t)
	if err := server.Client.ConfigSet(t.Context(), "maxmemory", "1").Err(); err != nil {
		t.Fatal(err)
	}
	if err := server.Client.ConfigResetStat(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	p.record(10)
	if c := p.m.settled(t); c.published != 10 || c.failed != 10 {
		t.Errorf("counts = %+v", c)
	}
	if got, calls := length(t, server.Client), evals(t, server.Client); got != 10 || calls != "1" {
		t.Errorf("length = %d after %s calls, want 10 after 1", got, calls)
	}
	failedOnce(t, p, server.Addr, "error reply OOM")
}

// A server that lost its scripts needs no second call, and nothing is counted
// twice.
func TestScriptNotLoaded(t *testing.T) {
	server := testkit.RedisState(t)
	p := start(t, server.Addr, bySize())
	for range 3 {
		if err := server.Client.ScriptFlush(t.Context()).Err(); err != nil {
			t.Fatal(err)
		}
		p.record(10)
		p.m.settled(t)
	}
	if c, calls := p.m.read(), evals(t, server.Client); c.published != 30 || c.failed != 0 || calls != "3" ||
		length(t, server.Client) != 30 {
		t.Errorf("counts = %+v in %s calls", c, calls)
	}
}

// AC-OPS-07: closing publishes what is buffered, in as many batches as it
// takes, and an event recorded afterwards is counted.
func TestCloseFlushes(t *testing.T) {
	server := testkit.RedisState(t)
	cfg := settings()
	cfg.BatchWait = time.Second
	cfg.BatchSize = 1000
	p := start(t, server.Addr, cfg)
	p.record(2505)
	p.Close(t.Context())
	want := counts{accepted: 2505, published: 2505}
	if c := p.m.read(); c != want || length(t, server.Client) != 2505 {
		t.Errorf("counts = %+v, want %+v", c, want)
	}
	p.record(3)
	p.Close(t.Context())
	if c := p.m.read(); c.bufferClosed != 3 || c.accepted != 2505 {
		t.Errorf("after Close: counts = %+v", c)
	}
}

// AC-OPS-07: the publisher goes on after the end of the context given to New,
// which in the server is the one that a signal cancels to start the shutdown.
func TestPublishesAfterTheStartupContextEnds(t *testing.T) {
	server := testkit.RedisState(t)
	client := redis.NewClient(config.Redis{Addr: server.Addr, PoolSize: 4, Timeout: limit})
	t.Cleanup(func() { _ = client.Close() })
	m := &metrics{}
	cfg := settings()
	cfg.BatchWait, cfg.BatchSize = time.Second, 10
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := ingest.New(ctx, client, limit, cfg, m, slog.New(slog.DiscardHandler))
	cancel()
	publisher{Publisher: p}.record(25)
	p.Close(t.Context())

	if c := m.read(); c != (counts{accepted: 25, published: 25}) || length(t, server.Client) != 25 {
		t.Errorf("counts = %+v", c)
	}
}

// AC-EVT-06: captures that race with Close are each published or counted.
func TestRecordDuringClose(t *testing.T) {
	server := testkit.RedisState(t)
	p := start(t, server.Addr, settings())
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { p.record(500) })
	}
	p.Close(t.Context())
	wg.Wait()
	c := p.m.read()
	if c.accepted+c.bufferClosed+c.bufferFull != 4000 || c.published != c.accepted ||
		length(t, server.Client) != c.published {
		t.Errorf("counts = %+v, length %d", c, length(t, server.Client))
	}
}

// AC-OPS-07: with redis-state down or paused, closing ends within its limit,
// and what was not published is counted.
func TestCloseWithoutRedis(t *testing.T) {
	for _, test := range []struct {
		name    string
		breakIt func(testkit.DedicatedRedis, *testing.T)
		budget  time.Duration
	}{
		{"stopped", func(s testkit.DedicatedRedis, t *testing.T) { s.Stop(t) }, 10 * time.Second},
		{"paused", func(s testkit.DedicatedRedis, t *testing.T) { s.Pause(t) }, 800 * time.Millisecond},
		{"paused, no time left", func(s testkit.DedicatedRedis, t *testing.T) { s.Pause(t) }, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := testkit.DedicatedRedisState(t)
			cfg := settings()
			cfg.BatchWait = time.Second
			cfg.BatchSize = 100
			test.breakIt(server, t)
			p := start(t, server.Addr, cfg)
			p.record(2050)
			ctx, cancel := context.WithTimeout(t.Context(), test.budget)
			defer cancel()

			began := time.Now()
			p.Close(ctx)
			// Well under one call limit past the budget.
			if took := time.Since(began); took > test.budget+limit/2 {
				t.Errorf("Close took %s with %s", took, test.budget)
			}
			c := p.m.read()
			if c.accepted != 2050 || c.published != 0 || c.failed+c.shutdown != 2050 {
				t.Errorf("counts = %+v", c)
			}
			if test.name != "stopped" && c.shutdown == 0 {
				t.Errorf("counts = %+v, want events dropped at shutdown", c)
			}
			t.Logf("counts = %+v", c)
		})
	}
}
