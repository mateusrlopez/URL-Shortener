package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/stream"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// eventSamples are all the series of the events.
var eventSamples = []string{
	"events_accepted_total", "events_published_total", "events_pending",
	"events_stored_total", "events_duplicate_total",
	`events_dropped_total{location="consumer",reason="malformed"}`,
	`events_dropped_total{location="consumer",reason="no_partition"}`,
	`events_dropped_total{location="consumer",reason="failed"}`,
	`events_dropped_total{location="buffer",reason="full"}`,
	`events_dropped_total{location="buffer",reason="closed"}`,
	`events_dropped_total{location="buffer",reason="shutdown"}`,
	`events_dropped_total{location="stream",reason="full"}`,
	`events_dropped_total{location="stream",reason="failed"}`,
}

// events reads the event metrics of an instance, each of which must be there.
func events(t *testing.T, s *running) map[string]int {
	t.Helper()
	_, body := get(t, s.client, s.metricURL+"/metrics")
	values := map[string]int{}
	for line := range strings.Lines(body) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		if n, err := strconv.ParseFloat(value, 64); err == nil && strings.HasPrefix(name, "events_") {
			values[name] = int(n)
		}
	}
	for _, name := range eventSamples {
		if _, ok := values[name]; !ok {
			t.Fatalf("/metrics misses %s", name)
		}
	}
	if len(values) != len(eventSamples) {
		t.Fatalf("event series = %v", values)
	}
	return values
}

const (
	accepted     = "events_accepted_total"
	published    = "events_published_total"
	bufferFull   = `events_dropped_total{location="buffer",reason="full"}`
	streamFull   = `events_dropped_total{location="stream",reason="full"}`
	streamFailed = `events_dropped_total{location="stream",reason="failed"}`
)

// settledEvents waits until every accepted event is published or dropped.
func settledEvents(t *testing.T, s *running) map[string]int {
	t.Helper()
	for deadline := time.Now().Add(waitLimit); ; time.Sleep(10 * time.Millisecond) {
		v := events(t, s)
		if v[published]+v[streamFull]+v[streamFailed] == v[accepted] {
			return v
		}
		if time.Now().After(deadline) {
			t.Fatalf("events not settled: %v", v)
		}
	}
}

// visit sends n GET and n HEAD for each address, and checks every status. It
// returns how long the slowest request took.
func visit(t *testing.T, s *running, n int) (slowest time.Duration) {
	t.Helper()
	for range n {
		for path, want := range map[string]int{"/events1": 302, "/a/events": 302, "/nothing": 404} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				req, err := http.NewRequestWithContext(t.Context(), method, s.publicURL+path, nil)
				if err != nil {
					t.Fatal(err)
				}
				began := time.Now()
				res, err := s.client.Do(req)
				if err != nil {
					t.Fatalf("%s %s: %v", method, path, err)
				}
				slowest = max(slowest, time.Since(began))
				_ = res.Body.Close()
				if res.StatusCode != want {
					t.Errorf("%s %s = %d, want %d", method, path, res.StatusCode, want)
				}
			}
		}
	}
	return slowest
}

// withoutConsumer leaves what is published in the stream, to be looked at.
func withoutConsumer(a *app) {
	a.startConsumer = func(context.Context) func(context.Context) { return func(context.Context) {} }
}

// publishing runs an instance with two links, a redis-state and ingest settings,
// and no consumer.
func publishing(t *testing.T, state string, ingest config.Ingest) *running {
	t.Helper()
	db, cache := testkit.Postgres(t), testkit.RedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "events1"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "events"})
	s := startConfig(t, config.Config{
		Database: testDatabase(db.DSN), RedisCache: testRedis(cache.Addr), RedisState: testRedis(state),
		Ingest: ingest, ShutdownTimeout: waitLimit,
	}, withoutConsumer)
	s.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return s
}

var fastIngest = config.Ingest{BufferSize: 1000, BatchSize: 10, BatchWait: 10 * time.Millisecond, StreamCap: 1000}

// AC-EVT-01, AC-EVT-06, AC-OPS-08 (partial): the instance publishes one event
// for each GET answered with 302, and counts them, from zero.
func TestEventsArePublished(t *testing.T) {
	state := testkit.RedisState(t)
	s := publishing(t, state.Addr, fastIngest)
	for name, value := range events(t, s) {
		if value != 0 {
			t.Errorf("%s = %d before any visit", name, value)
		}
	}
	visit(t, s, 20)

	v := settledEvents(t, s)
	if v[accepted] != 40 || v[published] != 40 || v[bufferFull] != 0 {
		t.Errorf("metrics = %v, want 40 published", v)
	}
	if n := state.Client.XLen(t.Context(), stream.Key).Val(); n != 40 {
		t.Errorf("length = %d, want 40", n)
	}
}

// AC-OPS-04, AC-EVT-07: with redis-state stopped, paused, at the cap of the
// stream or out of memory, redirects answer as ever and without waiting for
// it, and every event is counted.
func TestRedirectsWithoutRedisState(t *testing.T) {
	small := fastIngest
	small.StreamCap, small.BufferSize = 15, 20
	for name, test := range map[string]struct {
		breakIt func(*testing.T, testkit.DedicatedRedis)
		dropped string
	}{
		"stopped": {func(t *testing.T, r testkit.DedicatedRedis) { r.Stop(t) }, streamFailed},
		"paused":  {func(t *testing.T, r testkit.DedicatedRedis) { r.Pause(t) }, streamFailed},
		"full":    {func(*testing.T, testkit.DedicatedRedis) {}, streamFull},
		"out of memory": {func(t *testing.T, r testkit.DedicatedRedis) {
			if err := r.Client.ConfigSet(t.Context(), "maxmemory", "1").Err(); err != nil {
				t.Fatal(err)
			}
		}, streamFailed},
	} {
		t.Run(name, func(t *testing.T) {
			state := testkit.DedicatedRedisState(t)
			s := publishing(t, state.Addr, small)
			test.breakIt(t, state)

			// A publishing call may take 500 ms, and no request waits for one.
			if slowest := visit(t, s, 100); slowest > 400*time.Millisecond {
				t.Errorf("the slowest request took %s", slowest)
			}

			v := settledEvents(t, s)
			if v[accepted]+v[bufferFull] != 200 || v[test.dropped] == 0 || v[published]+v[test.dropped] != v[accepted] {
				t.Errorf("metrics = %v, want 200 events, all published or %s", v, test.dropped)
			}
			if name == "full" && v[published] != 15 {
				t.Errorf("published = %d, want the cap, 15", v[published])
			}
		})
	}
}

// AC-OPS-07: a shutdown publishes what is buffered, after the requests end and
// before the client of redis-state closes.
func TestShutdownPublishesTheBuffer(t *testing.T) {
	state := testkit.RedisState(t)
	// Nothing is published before the shutdown.
	s := publishing(t, state.Addr, config.Ingest{BufferSize: 1000, BatchSize: 1000, BatchWait: 30 * time.Second, StreamCap: 1000})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { visit(t, s, 10) })
	}
	wg.Wait()
	if n := state.Client.XLen(t.Context(), stream.Key).Val(); n != 0 {
		t.Fatalf("length = %d before the shutdown", n)
	}
	s.stop()
	if err := receive(t, s.done); err != nil {
		t.Errorf("serve = %v", err)
	}
	if n := state.Client.XLen(t.Context(), stream.Key).Val(); n != 80 {
		t.Errorf("length = %d, want 80", n)
	}
}

// AC-OPS-07: the visit of a request that is in flight when the shutdown starts
// is published: the publisher closes after the requests end.
func TestShutdownPublishesTheVisitInFlight(t *testing.T) {
	db, cache, state := testkit.Postgres(t), testkit.RedisCache(t), testkit.RedisState(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "flight1"})
	arrived, release := make(chan struct{}), make(chan struct{})
	s := startConfig(t, config.Config{
		Database: testDatabase(db.DSN), RedisCache: testRedis(cache.Addr), RedisState: testRedis(state.Addr),
		Ingest: fastIngest, ShutdownTimeout: waitLimit,
	}, func(a *app) {
		withoutConsumer(a)
		next := a.public.Handler
		a.public.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(arrived)
			<-release
			next.ServeHTTP(w, r)
		})
	})
	s.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	status := make(chan int, 1)
	go func() {
		res, err := s.client.Get(s.publicURL + "/flight1")
		if err != nil {
			status <- 0
			return
		}
		_ = res.Body.Close()
		status <- res.StatusCode
	}()
	receive(t, arrived)

	s.stop()
	waitRefused(t, strings.TrimPrefix(s.publicURL, "http://"))
	close(release)

	if code := receive(t, status); code != http.StatusFound {
		t.Errorf("status = %d, want 302", code)
	}
	if err := receive(t, s.done); err != nil {
		t.Errorf("serve = %v", err)
	}
	if n := state.Client.XLen(t.Context(), stream.Key).Val(); n != 1 {
		t.Errorf("length = %d, want 1", n)
	}
}

// AC-OPS-07: with redis-state paused and more buffered than there is time to
// publish, the pending email is sent, and the accounts close while the
// publisher is still publishing, not after it: a message asked for by then is no
// longer taken.
func TestShutdownClosesAccountsWhilePublishing(t *testing.T) {
	addr, messages := slowSMTPServer(t, 500*time.Millisecond)
	db, state := testkit.Postgres(t), testkit.DedicatedRedisState(t)
	a := build(t, config.Config{
		HTTPAddr:    "127.0.0.1:0",
		MetricsAddr: "127.0.0.1:0",
		// Less than the 20 calls of 500 ms that the events below would take.
		ShutdownTimeout: 5 * time.Second,
		Database:        testDatabase(db.DSN),
		RedisState:      testRedis(state.Addr),
		Ingest:          fastIngest,
		Mail:            config.Mail{SMTPAddr: addr, From: "no-reply@app.localhost"},
	})
	state.Pause(t)
	signUp := func(i int) {
		t.Helper()
		rec := serveHost(a, http.MethodPost, "app.localhost", "/api/v1/auth/signup",
			`{"firstName":"Ana","lastName":"Lima","email":"person`+strconv.Itoa(i)+`@example.com","password":"a long fictitious password"}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("sign-up = %d %s, want 202", rec.Code, rec.Body)
		}
	}
	const n = 8
	for i := range n {
		signUp(i)
	}
	for range 200 {
		a.publisher.Record(links.ID{}, "", "", "")
	}
	if len(messages) == n {
		t.Fatal("no email is pending at the start of the shutdown")
	}

	done := make(chan error, 1)
	go func() { done <- a.shutdown(context.Background()) }()
	// Well into the 5 s that the publisher takes.
	time.Sleep(time.Second)
	signUp(n)

	if err := receive(t, done); err != nil {
		t.Errorf("shutdown = %v, want nil", err)
	}
	if got := len(messages); got != n {
		t.Errorf("messages sent when the shutdown returned = %d, want the %d pending ones", got, n)
	}
}
