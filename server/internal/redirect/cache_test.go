package redirect_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/observability"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/redis"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
	"github.com/mateusrlopez/URL-Shortener/server/internal/redirect"
)

const (
	// lifetime is the 5 s of the requirements.
	lifetime = 5 * time.Second
	// patient is a Redis limit that a busy machine does not reach, for the
	// tests that are not about the limit.
	patient = 500 * time.Millisecond
	// standard is the default of the server.
	standard = 50 * time.Millisecond
)

// cached is a Cache with the client that the server would give it.
type cached struct {
	*redirect.Cache
	metrics *observability.Metrics
	client  *goredis.Client
	// logs is what the cache logs.
	logs *logBuffer
}

// defaults is the protection of a server without settings of its own.
var defaults = config.Protection{BreakerFailures: 10, BreakerPause: time.Second, ReadLimit: 100}

func newCache(t *testing.T, next redirect.Links, addr string, timeout time.Duration) cached {
	t.Helper()
	return newProtected(t, next, addr, timeout, defaults)
}

func newProtected(t *testing.T, next redirect.Links, addr string, timeout time.Duration,
	protection config.Protection,
) cached {
	t.Helper()
	client := redis.NewClient(config.Redis{Addr: addr, PoolSize: 20, Timeout: timeout})
	t.Cleanup(func() { _ = client.Close() })
	metrics, logs := observability.NewMetrics(), &logBuffer{}
	cache := redirect.NewCache(next, client, timeout, metrics, protection,
		observability.NewLogger(logs, slog.LevelDebug))
	return cached{cache, metrics, client, logs}
}

type counts struct{ hits, misses, errors, writeFailures int }

func (c counts) lookups() int { return c.hits + c.misses + c.errors }

func (c cached) counts(t *testing.T) counts {
	t.Helper()
	rec := httptest.NewRecorder()
	c.metrics.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	value := func(sample string) int {
		for line := range strings.Lines(string(body)) {
			if rest, ok := strings.CutPrefix(line, sample+" "); ok {
				n, err := strconv.ParseFloat(strings.TrimSpace(rest), 64)
				if err != nil {
					t.Fatal(err)
				}
				return int(n)
			}
		}
		t.Fatalf("/metrics misses %s", sample)
		return 0
	}
	return counts{
		hits:          value(`cache_lookups_total{result="hit"}`),
		misses:        value(`cache_lookups_total{result="miss"}`),
		errors:        value(`cache_lookups_total{result="error"}`),
		writeFailures: value("cache_write_failures_total"),
	}
}

// reader is the links module with a count of the reads, and with a step that a
// test may put between a read and its result.
type reader struct {
	next  redirect.Links
	reads atomic.Int32
	after atomic.Pointer[func()]
}

func newReader(next redirect.Links) *reader { return &reader{next: next} }

func (r *reader) then(f func()) { r.after.Store(&f) }

func (r *reader) done(target links.Target, err error) (links.Target, error) {
	r.reads.Add(1)
	if f := r.after.Load(); f != nil {
		(*f)()
	}
	return target, err
}

func (r *reader) ResolveKey(ctx context.Context, key string) (links.Target, error) {
	return r.done(r.next.ResolveKey(ctx, key))
}

func (r *reader) ResolveAlias(ctx context.Context, alias string) (links.Target, error) {
	return r.done(r.next.ResolveAlias(ctx, alias))
}

// gate holds the first read after it has read, until release.
type gate struct {
	entered chan struct{}
	release func()
}

func (r *reader) hold(t *testing.T) gate {
	t.Helper()
	entered, released := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	r.then(func() {
		if first.CompareAndSwap(false, true) {
			close(entered)
			<-released
		}
	})
	release := sync.OnceFunc(func() { close(released) })
	t.Cleanup(release)
	return gate{entered: entered, release: release}
}

// waiters returns a channel that receives once for each request that starts to
// wait for a read.
func (c cached) waiters() <-chan struct{} {
	waiting := make(chan struct{}, 1000)
	c.OnWaiting(func() { waiting <- struct{}{} })
	return waiting
}

func await(t *testing.T, ch <-chan struct{}, n int) {
	t.Helper()
	for range n {
		select {
		case <-ch:
		case <-time.After(30 * time.Second):
			t.Fatal("timed out")
		}
	}
}

type result struct {
	target links.Target
	err    error
}

// resolving runs one resolution of a key in the background.
func resolving(ctx context.Context, resolve func(context.Context, string) (links.Target, error), address string) <-chan result {
	ch := make(chan result, 1)
	go func() {
		target, err := resolve(ctx, address)
		ch <- result{target, err}
	}()
	return ch
}

func deactivate(t *testing.T, pool *pgxpool.Pool, key string) {
	t.Helper()
	tag, err := pool.Exec(t.Context(), "UPDATE links SET deactivated_at = now() WHERE key = $1", key)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("deactivate: %v", err)
	}
}

func entryEnd(t *testing.T, client *goredis.Client, name string) time.Time {
	t.Helper()
	ms, err := client.Do(t.Context(), "PEXPIRETIME", name).Int64()
	if err != nil || ms < 0 {
		t.Fatalf("PEXPIRETIME %s = %d, %v", name, ms, err)
	}
	return time.UnixMilli(ms)
}

// stopsWithin asks every site for path until all answer 410. A request that
// was sent 5 s or more after the deactivation must never get a 302.
func stopsWithin(t *testing.T, path string, deactivatedAt time.Time, sites ...*site) {
	t.Helper()
	for stopped := 0; stopped < len(sites); time.Sleep(50 * time.Millisecond) {
		stopped = 0
		for i, s := range sites {
			sent := time.Now()
			switch got := s.do(t, http.MethodGet, path); got.status {
			case http.StatusGone:
				stopped++
			case http.StatusFound:
				if sent.Sub(deactivatedAt) >= lifetime {
					t.Fatalf("instance %d still redirected %s after the deactivation", i, sent.Sub(deactivatedAt))
				}
			default:
				t.Fatalf("instance %d answered %d", i, got.status)
			}
		}
	}
}

// AC-RED-07: two instances share one Redis, and a deactivated link stops on
// both within 5 s, also when a read of it was slow.
func TestDeactivationAcrossInstances(t *testing.T) {
	t.Parallel()
	for name, delay := range map[string]time.Duration{"fast read": 0, "slow read": time.Second} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db, server := testkit.Postgres(t), testkit.RedisCache(t)
			linkstest.Insert(t, db.Pool, linkstest.Link{Key: "gone001"})
			slow := newReader(links.NewStore(redirectPool(t, db.DSN, 4)))
			first := newCache(t, slow, server.Addr, patient)
			second := newCache(t, links.NewStore(redirectPool(t, db.DSN, 4)), server.Addr, patient)
			a, b := serve(t, first, time.Now), serve(t, second, time.Now)

			var entered, deactivatedAt time.Time
			// The link is deactivated after it was read, and before the answer.
			slow.then(func() {
				entered = time.Now()
				deactivate(t, db.Pool, "gone001")
				deactivatedAt = time.Now()
				time.Sleep(delay)
			})
			if got := a.do(t, http.MethodGet, "/gone001"); got.status != http.StatusFound {
				t.Fatalf("status = %d, want 302", got.status)
			}
			slow.after.Store(nil)
			// The lifetime counts from the start of the read, which was before
			// entered, and not from its end or from the write.
			if end := entryEnd(t, server.Client, "link:v1:key:gone001"); end.After(entered.Add(lifetime)) {
				t.Errorf("the entry ends %s after the read started", end.Sub(entered))
			}
			// The other instance serves what the first one wrote.
			if got := b.do(t, http.MethodGet, "/gone001"); got.status != http.StatusFound {
				t.Errorf("status = %d, want 302 from the shared entry", got.status)
			}
			if got := second.counts(t); got.hits != 1 {
				t.Errorf("second instance: %+v, want a hit", got)
			}
			stopsWithin(t, "/gone001", deactivatedAt, a, b)
		})
	}
}

// AC-RED-07, AC-OPS-03: what is left of the 5 s when a read ends is what the
// entry lasts, and nothing is stored when nothing is left.
func TestLifetimeCountsFromTheStartOfTheRead(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "slow001"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "slow002"})
	r := newReader(links.NewStore(redirectPool(t, db.DSN, 2)))
	c := newCache(t, r, server.Addr, patient)
	start := time.Now().Truncate(time.Millisecond)
	now := newClock(start)
	c.SetClock(now.read)

	for key, took := range map[string]time.Duration{"slow001": time.Second, "slow002": lifetime} {
		now.set(start)
		r.then(func() { now.set(start.Add(took)) })
		if _, err := c.ResolveKey(t.Context(), key); err != nil {
			t.Fatal(err)
		}
	}
	if end := entryEnd(t, server.Client, "link:v1:key:slow001"); !end.Equal(start.Add(lifetime)) {
		t.Errorf("the entry of a read that took 1 s ends %s after its start, want 5 s", end.Sub(start))
	}
	if n, err := server.Client.Exists(t.Context(), "link:v1:key:slow002").Result(); err != nil || n != 0 {
		t.Errorf("a read that took 5 s was stored: %d, %v", n, err)
	}
	if got := c.counts(t); got.writeFailures != 0 {
		t.Errorf("counts = %+v", got)
	}

	// An entry past its end is not served, even if Redis still has it.
	r.after.Store(nil)
	now.set(start.Add(lifetime))
	if _, err := c.ResolveKey(t.Context(), "slow001"); err != nil {
		t.Fatal(err)
	}
	if got := c.counts(t); got.hits != 0 || r.reads.Load() != 3 {
		t.Errorf("counts = %+v with %d reads, want the entry read again", got, r.reads.Load())
	}
}

// AC-RED-07: a write that this side gave up on, and that Redis carries out much
// later, ends at the same instant.
func TestWriteThatArrivesLate(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.DedicatedRedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "late001"})
	r := newReader(links.NewStore(redirectPool(t, db.DSN, 2)))
	c := newCache(t, r, server.Addr, standard)
	held := r.hold(t)

	before := time.Now()
	done := resolving(t.Context(), c.ResolveKey, "late001")
	await(t, held.entered, 1)
	entered := time.Now()
	// The lookup has left a connection open, so the write is sent into it.
	server.Pause(t)
	held.release()
	if got := <-done; got.err != nil {
		t.Fatalf("a write that timed out failed the read: %v", got.err)
	}
	if got := c.counts(t); got.writeFailures != 1 {
		t.Fatalf("counts = %+v, want a failed write", got)
	}
	time.Sleep(time.Second)
	server.Resume(t)

	deadline := time.Now().Add(10 * time.Second)
	for {
		n, err := server.Client.Exists(t.Context(), "link:v1:key:late001").Result()
		if err == nil && n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the late write did not happen (%v), after %s", err, time.Since(before))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if end := entryEnd(t, server.Client, "link:v1:key:late001"); end.After(entered.Add(lifetime)) {
		t.Errorf("the late entry ends %s after the read started", end.Sub(entered))
	}
}

// AC-RED-08: a cached link expires at the exact instant, decided on every
// visit.
func TestCachedLinkExpiresAtTheInstant(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	// The microsecond that PostgreSQL keeps.
	expiresAt := time.Date(2030, 1, 1, 0, 0, 0, 123456000, time.UTC)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "expires", ExpiresAt: &expiresAt})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "expires", ExpiresAt: &expiresAt})
	r := newReader(links.NewStore(redirectPool(t, db.DSN, 2)))
	c := newCache(t, r, server.Addr, patient)
	now := newClock(expiresAt.Add(-time.Microsecond))
	s := serve(t, c, now.read)

	for _, path := range []string{"/expires", "/a/expires"} {
		now.set(expiresAt.Add(-time.Microsecond))
		s.expect(t, path, http.StatusFound, "https://example.com/")
		now.set(expiresAt)
		s.expect(t, path, http.StatusGone, expired)
	}
	// Each address was read once, and the answers after that came from Redis.
	if got := c.counts(t); r.reads.Load() != 2 || got.hits != 6 || got.misses != 2 {
		t.Errorf("counts = %+v with %d reads, want 6 hits and 2 reads", got, r.reads.Load())
	}
}

// AC-RED-09: an address that was asked for before it existed works at once.
func TestNewLinkWorksAtOnce(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	c := newCache(t, links.NewStore(redirectPool(t, db.DSN, 2)), server.Addr, patient)
	s := serve(t, c, time.Now)

	s.expect(t, "/early01", http.StatusNotFound, notFound)
	s.expect(t, "/a/early", http.StatusNotFound, notFound)
	// Unknown addresses are not cached.
	if n, err := server.Client.DBSize(t.Context()).Result(); err != nil || n != 0 {
		t.Errorf("Redis has %d entries after unknown addresses, %v", n, err)
	}
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "early01"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "early"})
	s.expect(t, "/early01", http.StatusFound, "https://example.com/")
	s.expect(t, "/a/early", http.StatusFound, "https://example.com/")
}

// AC-RED-09: a request that joins a read which started before the link was
// created does not take its "not found".
func TestNewLinkDuringARunningRead(t *testing.T) {
	t.Parallel()
	for name, link := range map[string]linkstest.Link{"key": {Key: "racing1"}, "alias": {Alias: "racing1"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db, server := testkit.Postgres(t), testkit.RedisCache(t)
			r := newReader(links.NewStore(redirectPool(t, db.DSN, 2)))
			c := newCache(t, r, server.Addr, patient)
			resolve := c.ResolveKey
			if link.Alias != "" {
				resolve = c.ResolveAlias
			}
			held, waiting := r.hold(t), c.waiters()

			before := resolving(t.Context(), resolve, "racing1")
			await(t, held.entered, 1)
			linkstest.Insert(t, db.Pool, link)
			after := resolving(t.Context(), resolve, "racing1")
			await(t, waiting, 2)
			held.release()

			if got := <-before; !errors.Is(got.err, links.ErrNotFound) {
				t.Errorf("the request from before the link: %v, want not found", got.err)
			}
			if got := <-after; got.err != nil || got.target.Destination != "https://example.com/" {
				t.Errorf("the request from after the link: %+v, %v", got.target, got.err)
			}
			if n := r.reads.Load(); n != 2 {
				t.Errorf("%d reads, want 2", n)
			}
		})
	}
}

// AC-RED-07: a request does not take from a read that it joined what is already
// too old to be served.
func TestJoinedReadThatIsTooOld(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "tooold1"})
	r := newReader(links.NewStore(redirectPool(t, db.DSN, 2)))
	c := newCache(t, r, server.Addr, patient)
	start := time.Now()
	now := newClock(start)
	c.SetClock(now.read)
	held, waiting := r.hold(t), c.waiters()

	first := resolving(t.Context(), c.ResolveKey, "tooold1")
	await(t, held.entered, 1)
	deactivate(t, db.Pool, "tooold1")
	now.set(start.Add(lifetime))
	second := resolving(t.Context(), c.ResolveKey, "tooold1")
	await(t, waiting, 2)
	held.release()

	<-first
	if got := <-second; got.err != nil || got.target.DeactivatedAt == nil {
		t.Errorf("got %+v, %v, want the deactivated link from a new read", got.target, got.err)
	}
}

// Concurrent requests for one link cause one read, and a key and an alias with
// the same text are different reads.
func TestConcurrentReadsAreMerged(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "popular", Destination: "https://example.com/key"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "popular", Destination: "https://example.com/alias"})
	r := newReader(links.NewStore(redirectPool(t, db.DSN, 4)))
	c := newCache(t, r, server.Addr, patient)
	release := make(chan struct{})
	r.then(func() { <-release })
	waiting := c.waiters()

	const each = 50
	var keys, aliases []<-chan result
	for range each {
		keys = append(keys, resolving(t.Context(), c.ResolveKey, "popular"))
		aliases = append(aliases, resolving(t.Context(), c.ResolveAlias, "Popular"))
	}
	await(t, waiting, 2*each)
	close(release)

	for want, results := range map[string][]<-chan result{"key": keys, "alias": aliases} {
		for _, ch := range results {
			if got := <-ch; got.err != nil || got.target.Destination != "https://example.com/"+want {
				t.Fatalf("%s: %+v, %v", want, got.target, got.err)
			}
		}
	}
	if n := r.reads.Load(); n != 2 {
		t.Errorf("%d reads, want one for the key and one for the alias", n)
	}
}

// One client that leaves, the one that started the read included, does not end
// the read for the others, and each request obeys its own limit.
func TestClientThatLeavesAMergedRead(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "leaving"})
	r := newReader(links.NewStore(redirectPool(t, db.DSN, 2)))
	c := newCache(t, r, server.Addr, patient)
	held, waiting := r.hold(t), c.waiters()

	ctx, leave := context.WithCancel(t.Context())
	first := resolving(ctx, c.ResolveKey, "leaving")
	await(t, held.entered, 1)
	second := resolving(t.Context(), c.ResolveKey, "leaving")
	await(t, waiting, 2)
	leave()
	if got := <-first; !errors.Is(got.err, context.Canceled) {
		t.Errorf("the client that left: %v", got.err)
	}
	short, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if got := <-resolving(short, c.ResolveKey, "leaving"); !errors.Is(got.err, context.DeadlineExceeded) {
		t.Errorf("the request with a short limit: %v", got.err)
	}
	held.release()
	if got := <-second; got.err != nil {
		t.Errorf("the client that stayed: %v", got.err)
	}
	if n := r.reads.Load(); n != 1 {
		t.Errorf("%d reads, want 1", n)
	}
}

// A merged read has a limit of its own, which the end of its requests does not
// move.
func TestMergedReadIsBounded(t *testing.T) {
	t.Parallel()
	server := testkit.RedisCache(t)
	ctx, cancel := context.WithCancel(t.Context())
	checked := make(chan struct{})
	c := newCache(t, resolver(func(read context.Context) (links.Target, error) {
		defer close(checked)
		cancel()
		if deadline, ok := read.Deadline(); !ok || time.Until(deadline) > 1500*time.Millisecond {
			t.Errorf("the read has a deadline = %v, %s away", ok, time.Until(deadline))
		}
		if err := read.Err(); err != nil {
			t.Errorf("the read ended with its request: %v", err)
		}
		return links.Target{}, links.ErrNotFound
	}), server.Addr, patient)
	<-resolving(ctx, c.ResolveKey, "bounded")
	await(t, checked, 1)
}

// A panic or an error of a read reaches who waited for it, and no later
// request.
func TestFailedReadLeavesNothingStuck(t *testing.T) {
	t.Parallel()
	server := testkit.RedisCache(t)
	var reads atomic.Int32
	c := newCache(t, resolver(func(context.Context) (links.Target, error) {
		switch reads.Add(1) {
		case 1:
			panic("secret1 https://example.com/secret")
		case 2:
			return links.Target{}, errors.New("the database failed")
		}
		return links.Target{Destination: "https://example.com/"}, nil
	}), server.Addr, patient)

	_, err := c.ResolveKey(t.Context(), "secret1")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("after a panic: %v", err)
	}
	if _, err := c.ResolveKey(t.Context(), "secret1"); err == nil {
		t.Error("the second read did not fail")
	}
	if got, err := c.ResolveKey(t.Context(), "secret1"); err != nil || got.Destination == "" {
		t.Errorf("after the failures: %+v, %v", got, err)
	}
}

// AC-RED-01: the destination comes back byte for byte from the cache too.
func TestCachedDestinationByteForByte(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	const base = "https://example.com/"
	destinations := []string{
		base + "a b", base + "%20%2F%3f?q=%C3%A9&r=a+b", base + "path/../up/./here//twice",
		base + "café/日本語/🙂?q=ação#é", base + `<>"'{}|\^` + "`",
		"HTTP://User:Pw@EXAMPLE.com:80", base + strings.Repeat("é", 2048-len(base)),
	}
	for i, destination := range destinations {
		linkstest.Insert(t, db.Pool, linkstest.Link{Key: "bytes0" + string(rune('A'+i)), Destination: destination})
	}
	c := newCache(t, links.NewStore(redirectPool(t, db.DSN, 2)), server.Addr, patient)
	s := serve(t, c, time.Now)

	for i, destination := range destinations {
		// The first request reads the database, and HEAD and the second GET
		// read Redis.
		for range 2 {
			s.expect(t, "/bytes0"+string(rune('A'+i)), http.StatusFound, destination)
		}
	}
	if got := c.counts(t); got.misses != len(destinations) || got.hits != 3*len(destinations) || got.lookups() != 4*len(destinations) {
		t.Errorf("counts = %+v", got)
	}
}

// An entry that cannot be decoded is a miss and is replaced. It is never an
// error or a wrong redirect.
func TestCorruptedEntry(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "corrupt", Destination: "https://example.com/right"})
	c := newCache(t, links.NewStore(redirectPool(t, db.DSN, 2)), server.Addr, patient)
	s := serve(t, c, time.Now)
	const name = "link:v1:key:corrupt"

	future := time.Now().Add(time.Hour)
	whole := redirect.EncodeEntry(links.Target{Destination: "https://example.com/right"}, future)
	otherVersion := append([]byte{2}, whole[1:]...)
	for what, spoil := range map[string]func() error{
		"garbage":       func() error { return server.Client.Set(t.Context(), name, "garbage", 0).Err() },
		"empty":         func() error { return server.Client.Set(t.Context(), name, "", 0).Err() },
		"cut":           func() error { return server.Client.Set(t.Context(), name, whole[:len(whole)-6], 0).Err() },
		"other version": func() error { return server.Client.Set(t.Context(), name, otherVersion, 0).Err() },
		"wrong type": func() error {
			if err := server.Client.Del(t.Context(), name).Err(); err != nil {
				return err
			}
			return server.Client.HSet(t.Context(), name, "a", "b").Err()
		},
	} {
		if err := spoil(); err != nil {
			t.Fatal(err)
		}
		before := c.counts(t)
		if got := s.do(t, http.MethodGet, "/corrupt"); got.status != http.StatusFound || got.header.Get("Location") != "https://example.com/right" {
			t.Errorf("%s: %d to %q", what, got.status, got.header.Get("Location"))
		}
		s.do(t, http.MethodGet, "/corrupt")
		after := c.counts(t)
		if after.misses != before.misses+1 || after.hits != before.hits+1 || after.errors != 0 {
			t.Errorf("%s: counts went from %+v to %+v, want one miss and then a hit", what, before, after)
		}
	}
}

// AC-RED-02, AC-RED-03, AC-RED-04: keys and aliases are apart in the cache,
// keys keep their case, and an address that cannot exist reaches neither Redis
// nor the database.
func TestCachedAddresses(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "AbCdEf1", Destination: "https://example.com/upper"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "abcdef1", Destination: "https://example.com/lower"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "abcdef1", Destination: "https://example.com/alias"})
	// What the Kelvin sign would become in lowercase.
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "key", Destination: "https://example.com/key"})
	r := newReader(links.NewStore(redirectPool(t, db.DSN, 2)))
	c := newCache(t, r, server.Addr, patient)
	s := serve(t, c, time.Now)

	for range 2 {
		s.expect(t, "/AbCdEf1", http.StatusFound, "https://example.com/upper")
		s.expect(t, "/abcdef1", http.StatusFound, "https://example.com/lower")
		s.expect(t, "/ABCDEF1", http.StatusNotFound, notFound)
		for _, alias := range []string{"abcdef1", "ABCDEF1", "AbCdEf1"} {
			s.expect(t, "/a/"+alias, http.StatusFound, "https://example.com/alias")
		}
		s.expect(t, "/a/key", http.StatusFound, "https://example.com/key")
	}

	before, reads := c.counts(t), r.reads.Load()
	for _, path := range []string{
		"/abc123", "/abc12345", "/abc-123", "/abc%c3%a9123", "/" + strings.Repeat("a", 5000),
		"/a/ab", "/a/" + strings.Repeat("a", 33), "/a/under_score", "/a/%E2%84%AAey", "/a/abc%00",
	} {
		s.expect(t, path, http.StatusNotFound, notFound)
	}
	if got := c.counts(t); got != before || r.reads.Load() != reads {
		t.Errorf("impossible addresses: counts went from %+v to %+v, with %d new reads", before, got, r.reads.Load()-reads)
	}
}

// AC-OPS-01 (partial), AC-OPS-02 (partial), AC-OPS-08 (partial): with Redis
// stopped or silent, links are read from the database within the limit, the
// failures are counted and not logged, and caching resumes when it returns.
func TestRedisDownAndBack(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.DedicatedRedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "outage1"})
	// A breaker that stays closed, so that every request makes its calls: what
	// it does in an outage is in protection_test.go.
	unbroken := defaults
	unbroken.BreakerFailures = 1000
	c := newProtected(t, links.NewStore(redirectPool(t, db.DSN, 4)), server.Addr, standard, unbroken)
	s := serve(t, c, time.Now)

	began := time.Now()
	asked := 0
	redirects := func() {
		t.Helper()
		asked++
		start := time.Now()
		if got := s.do(t, http.MethodGet, "/outage1"); got.status != http.StatusFound {
			t.Fatalf("status = %d, want 302", got.status)
		}
		// Two calls of 50 ms and a read of the database.
		if elapsed := time.Since(start); elapsed >= time.Second {
			t.Errorf("answered after %s", elapsed)
		}
	}
	resumes := func() {
		t.Helper()
		hits := c.counts(t).hits
		for deadline := time.Now().Add(30 * time.Second); c.counts(t).hits == hits; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("no hit again: %+v", c.counts(t))
			}
			redirects()
		}
	}
	fails := func() {
		t.Helper()
		before := c.counts(t)
		// More than the pool has connections.
		for range 50 {
			redirects()
		}
		after := c.counts(t)
		if after.errors != before.errors+50 || after.writeFailures != before.writeFailures+50 {
			t.Errorf("counts went from %+v to %+v, want 50 errors and 50 failed writes", before, after)
		}
	}

	resumes()
	server.Pause(t)
	fails()
	server.Resume(t)
	resumes()
	server.Stop(t)
	fails()
	server.Start(t)
	resumes()

	if got := c.counts(t); got.lookups() != asked {
		t.Errorf("counts = %+v for %d requests", got, asked)
	}
	// Of the cache, only the cause at a bounded rate, and not a line for each of
	// the failed calls.
	causes := strings.Count(c.logs.String(), "\n")
	if most := 1 + int(time.Since(began)/(10*time.Second)); causes < 1 || causes > most ||
		causes != strings.Count(c.logs.String(), `"level":"WARN","msg":"redis-cache call failed"`) {
		t.Errorf("want 1 to %d lines with the cause of the Redis failures:\n%s", most, c.logs)
	}
	// Only the line of each request.
	for line := range strings.Lines(s.logs.String()) {
		if !strings.Contains(line, `"level":"INFO","msg":"request"`) {
			t.Fatalf("the log has a line about the failures: %s", line)
		}
	}
}

// AC-OPS-03: with PostgreSQL stopped, a cached link works until its 5 s end
// and then answers 503 in time, and recovers with the database.
func TestDatabaseDownWithACachedLink(t *testing.T) {
	t.Parallel()
	db, server := testkit.DedicatedPostgres(t), testkit.RedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "outage1"})
	c := newCache(t, links.NewStore(redirectPool(t, db.DSN, 2)), server.Addr, patient)
	s := serve(t, c, time.Now)

	s.expect(t, "/outage1", http.StatusFound, "https://example.com/")
	end := entryEnd(t, server.Client, "link:v1:key:outage1")
	db.Stop(t)
	served := 0
	for {
		sent := time.Now()
		got := s.do(t, http.MethodGet, "/outage1")
		if got.status != http.StatusFound {
			if time.Now().Before(end) {
				t.Errorf("status = %d, %s before the end of the entry", got.status, time.Until(end))
			}
			break
		}
		served++
		if sent.After(end) {
			t.Fatalf("redirected %s after the end of the entry", sent.Sub(end))
		}
		time.Sleep(100 * time.Millisecond)
	}
	if served == 0 {
		t.Error("the cached link never redirected with the database stopped")
	}
	s.expect503(t, "/outage1")
	db.Start(t)
	s.recover(t, "/outage1")
}

// AC-RED-02: an alias has one address, so its spellings share one read and one
// entry.
func TestAliasSpellingsShareOneEntry(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "promo"})
	r := newReader(links.NewStore(redirectPool(t, db.DSN, 4)))
	c := newCache(t, r, server.Addr, patient)
	held, waiting := r.hold(t), c.waiters()

	var results []<-chan result
	for _, spelling := range []string{"promo", "Promo", "PROMO"} {
		results = append(results, resolving(t.Context(), c.ResolveAlias, spelling))
	}
	await(t, waiting, len(results))
	held.release()
	for _, ch := range results {
		if got := <-ch; got.err != nil {
			t.Fatal(got.err)
		}
	}
	if n := r.reads.Load(); n != 1 {
		t.Errorf("%d reads, want 1", n)
	}
	if n, err := server.Client.DBSize(t.Context()).Result(); err != nil || n != 1 {
		t.Errorf("%d entries, %v, want 1", n, err)
	}
}

// A client that left still gets what is cached, and its leaving is not counted
// as a failure of Redis.
func TestClientThatLeftGetsAHit(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "lefthit"})
	c := newCache(t, links.NewStore(redirectPool(t, db.DSN, 2)), server.Addr, patient)
	if _, err := c.ResolveKey(t.Context(), "lefthit"); err != nil {
		t.Fatal(err)
	}

	ctx, leave := context.WithCancel(t.Context())
	leave()
	if _, err := c.ResolveKey(ctx, "lefthit"); err != nil {
		t.Errorf("resolve: %v", err)
	}
	if got := c.counts(t); got.hits != 1 || got.errors != 0 {
		t.Errorf("counts = %+v, want one hit and no error", got)
	}
}

// A call to Redis ends with the request's own limit when that comes before the
// limit of Redis.
func TestRedisCallObeysTheRequestDeadline(t *testing.T) {
	t.Parallel()
	server := testkit.DedicatedRedisCache(t)
	// Far above what the test waits for.
	const redisLimit = 20 * time.Second
	c := newCache(t, resolver(func(context.Context) (links.Target, error) {
		return links.Target{}, links.ErrNotFound
	}), server.Addr, redisLimit)
	server.Pause(t)

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	// The result may be either the read's or the request's deadline.
	_, _ = c.ResolveKey(ctx, "timeout")
	if elapsed := time.Since(start); elapsed >= redisLimit/2 {
		t.Errorf("returned after %s", elapsed)
	}
	if got := c.counts(t); got.errors != 1 {
		t.Errorf("counts = %+v, want the lookup to have failed", got)
	}
}

// The requests that waited for one read write its entry once.
func TestMergedReadIsWrittenOnce(t *testing.T) {
	t.Parallel()
	db, server := testkit.Postgres(t), testkit.RedisCache(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "written"})
	r := newReader(links.NewStore(redirectPool(t, db.DSN, 2)))
	c := newCache(t, r, server.Addr, patient)
	held, waiting := r.hold(t), c.waiters()

	var results []<-chan result
	for range 20 {
		results = append(results, resolving(t.Context(), c.ResolveKey, "written"))
	}
	await(t, waiting, len(results))
	held.release()
	for _, ch := range results {
		if got := <-ch; got.err != nil {
			t.Fatal(got.err)
		}
	}
	// Every request returns after the write.
	stats, err := server.Client.Info(t.Context(), "commandstats").Result()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stats, "cmdstat_set:calls=1,") {
		t.Errorf("want one SET:\n%s", stats)
	}
}
