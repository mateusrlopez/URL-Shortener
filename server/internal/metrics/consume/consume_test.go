package consume

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/stream"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/postgres"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

type counts struct {
	stored, duplicate, malformed, noPartition, failed int
}

type metrics struct {
	mu      sync.Mutex
	c       counts
	pending int
}

func (m *metrics) add(field *int, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	*field += n
}

func (m *metrics) EventsStored(n int)                     { m.add(&m.c.stored, n) }
func (m *metrics) EventsDuplicate(n int)                  { m.add(&m.c.duplicate, n) }
func (m *metrics) EventsDroppedConsumerMalformed(n int)   { m.add(&m.c.malformed, n) }
func (m *metrics) EventsDroppedConsumerNoPartition(n int) { m.add(&m.c.noPartition, n) }
func (m *metrics) EventsDroppedConsumerFailed(n int)      { m.add(&m.c.failed, n) }
func (m *metrics) EventsPending(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pending = n
}

func (m *metrics) read() counts {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.c
}

func (m *metrics) gauge() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pending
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

// What no line of the log may hold.
const (
	secretReferrer = "https://secret-referrer.example/"
	secretAgent    = "secret-agent"
	secretIP       = "192.0.2.77"
)

const waitLimit = 30 * time.Second

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(waitLimit); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// database is a migrated database with the partitions of today on, and a pool
// as that of the events, with a shorter time limit.
type database struct {
	admin  *pgxpool.Pool
	events *store.Store
}

func newDatabase(t *testing.T, db testkit.DB) database {
	t.Helper()
	pool, err := postgres.NewPool(t.Context(), config.NewSecret(db.DSN),
		config.Pool{MaxConns: 4, Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	d := database{admin: db.Pool, events: store.New(pool)}
	d.createPartitions(t)
	return d
}

func (d database) createPartitions(t *testing.T) {
	t.Helper()
	lock, err := d.events.LockPartitions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release(t.Context())
	if _, err := lock.CreatePartitions(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
}

func (d database) exec(t *testing.T, sql string) {
	t.Helper()
	if _, err := d.admin.Exec(t.Context(), sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// rows is how many events are stored, which the total of the link agrees with.
func (d database) rows(t *testing.T) int {
	t.Helper()
	var rows, total int
	if err := d.admin.QueryRow(t.Context(),
		"SELECT (SELECT count(*) FROM access_events), (SELECT coalesce(sum(total), 0) FROM link_totals)",
	).Scan(&rows, &total); err != nil {
		t.Fatal(err)
	}
	if rows != total {
		t.Fatalf("%d rows and a total of %d", rows, total)
	}
	return rows
}

// trigger runs body before each row that has a referrer is inserted.
func (d database) trigger(t *testing.T, referrer, body string) {
	t.Helper()
	d.exec(t, "CREATE SEQUENCE attempts")
	d.exec(t, `CREATE FUNCTION on_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN `+body+` RETURN NEW; END $$`)
	d.exec(t, `CREATE TRIGGER on_insert BEFORE INSERT ON access_events FOR EACH ROW
		WHEN (NEW.referrer = '`+referrer+`') EXECUTE FUNCTION on_insert()`)
}

// refuse makes the database refuse the events of the referrer "poison", as data
// that it cannot store, and count each attempt.
func (d database) refuse(t *testing.T) {
	t.Helper()
	d.trigger(t, "poison", "PERFORM nextval('attempts'); RAISE check_violation;")
}

func (d database) attempts(t *testing.T) int {
	t.Helper()
	var n int
	err := d.admin.QueryRow(t.Context(),
		"SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM attempts").Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// lock makes every insert wait, until the returned function is called.
func (d database) lock(t *testing.T) (unlock func()) {
	t.Helper()
	tx, err := d.admin.BeginTx(t.Context(), pgx.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "LOCK TABLE access_events IN EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	unlock = sync.OnceFunc(func() { _ = tx.Rollback(context.Background()) })
	t.Cleanup(unlock)
	return unlock
}

var nextID struct {
	sync.Mutex
	n uint64
}

// newEvents makes n events of one link, each with its own ID.
func newEvents(n int, change func(*store.Event)) []store.Event {
	nextID.Lock()
	defer nextID.Unlock()
	events := make([]store.Event, n)
	for i := range events {
		nextID.n++
		e := store.Event{
			At: time.Now().UTC().Truncate(time.Microsecond), LinkID: links.ID{1},
			Referrer: secretReferrer, UserAgent: secretAgent, IP: netip.MustParseAddr(secretIP),
		}
		binary.BigEndian.PutUint64(e.ID[8:], nextID.n)
		if change != nil {
			change(&e)
		}
		events[i] = e
	}
	return events
}

func publish(t *testing.T, client *goredis.Client, events []store.Event) {
	t.Helper()
	pipe := client.Pipeline()
	for _, event := range events {
		pipe.XAdd(t.Context(), &goredis.XAddArgs{Stream: stream.Key, Values: stream.Encode(nil, event)})
	}
	if _, err := pipe.Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// quick are settings that make the waits of a test short.
func quick() config.Consumer {
	return config.Consumer{
		BatchSize: 100, BatchWait: 10 * time.Millisecond, ClaimAfter: 200 * time.Millisecond, MaxDeliveries: 5,
	}
}

type consumer struct {
	*Consumer
	m    *metrics
	logs *logs
}

func prepare(t *testing.T, addr string, cfg config.Consumer, events *store.Store) consumer {
	t.Helper()
	m, out := &metrics{}, &logs{}
	redisState := config.Redis{Addr: addr, PoolSize: 2, Timeout: 500 * time.Millisecond}
	c := newConsumer(t.Context(), redisState, cfg, events, m, slog.New(slog.NewJSONHandler(out, nil)))
	return consumer{c, m, out}
}

// run starts a prepared consumer, and closes it when the test ends.
func (c consumer) run(t *testing.T) consumer {
	t.Helper()
	c.start()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c.Close(ctx)
		for _, secret := range []string{secretReferrer, secretAgent, secretIP, "poison"} {
			if strings.Contains(c.logs.String(), secret) {
				t.Errorf("the log holds %q:\n%s", secret, c.logs.String())
			}
		}
	})
	return c
}

func startConsumer(t *testing.T, addr string, cfg config.Consumer, events *store.Store) consumer {
	t.Helper()
	return prepare(t, addr, cfg, events).run(t)
}

func length(t *testing.T, client *goredis.Client) int {
	t.Helper()
	n, err := client.XLen(t.Context(), stream.Key).Result()
	if err != nil {
		t.Fatal(err)
	}
	return int(n)
}

// pending is how many messages were delivered and not acknowledged.
func pending(client *goredis.Client) int {
	p, err := client.XPending(context.Background(), stream.Key, group).Result()
	if err != nil {
		return -1
	}
	return int(p.Count)
}

// drained waits for the stream to be empty, with nothing left behind.
func drained(t *testing.T, client *goredis.Client) {
	t.Helper()
	waitFor(t, "an empty stream", func() bool { return length(t, client) == 0 && pending(client) == 0 })
	if n := client.HLen(t.Context(), failuresKey).Val(); n != 0 {
		t.Errorf("%d counters of failures left", n)
	}
}

// AC-EVT-04: what is published, also before the group exists, is stored well
// within 2 s, acknowledged and deleted.
func TestStoresAndDeletes(t *testing.T) {
	t.Parallel()
	d := newDatabase(t, testkit.Postgres(t))
	state := testkit.RedisState(t)
	publish(t, state.Client, newEvents(250, nil))

	cfg := quick()
	cfg.BatchWait, cfg.ClaimAfter = 500*time.Millisecond, 30*time.Second
	c := startConsumer(t, state.Addr, cfg, d.events)
	drained(t, state.Client)

	began := time.Now()
	publish(t, state.Client, newEvents(10, nil))
	waitFor(t, "the new events", func() bool { return c.m.read().stored == 260 })
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("stored after %s", took)
	}
	drained(t, state.Client)
	if got := c.m.read(); got != (counts{stored: 260}) || d.rows(t) != 260 {
		t.Errorf("counts = %+v, rows = %d", got, d.rows(t))
	}
}

// AC-EVT-06: among 1,000 good ones, the message that the database always
// refuses, one that cannot be read and two of days without a partition are
// dropped and counted, and the good ones are stored.
func TestDropsOnlyTheBadOnes(t *testing.T) {
	t.Parallel()
	d := newDatabase(t, testkit.Postgres(t))
	d.refuse(t)
	state := testkit.RedisState(t)
	publish(t, state.Client, newEvents(500, nil))
	publish(t, state.Client, newEvents(1, func(e *store.Event) { e.Referrer = "poison" }))
	publish(t, state.Client, newEvents(500, nil))
	publish(t, state.Client, newEvents(1, func(e *store.Event) { e.At = e.At.AddDate(0, 0, -40) }))
	publish(t, state.Client, newEvents(1, func(e *store.Event) { e.At = e.At.AddDate(0, 0, 20) }))
	if err := state.Client.XAdd(t.Context(), &goredis.XAddArgs{
		Stream: stream.Key, Values: []any{"v", "9"},
	}).Err(); err != nil {
		t.Fatal(err)
	}

	cfg := quick()
	cfg.BatchSize = 1000
	c := startConsumer(t, state.Addr, cfg, d.events)
	drained(t, state.Client)

	want := counts{stored: 1000, malformed: 1, noPartition: 2, failed: 1}
	waitFor(t, "the counts", func() bool { return c.m.read() == want })
	if n := d.rows(t); n != 1000 {
		t.Errorf("%d rows, want 1000", n)
	}
}

// AC-EVT-06: a message is dropped after exactly the configured number of failed
// deliveries, each at least ClaimAfter after the one before, also when another
// consumer takes it over.
func TestDropsAfterTheFailedDeliveries(t *testing.T) {
	t.Parallel()
	d := newDatabase(t, testkit.Postgres(t))
	d.refuse(t)
	state := testkit.RedisState(t)
	publish(t, state.Client, newEvents(1, func(e *store.Event) { e.Referrer = "poison" }))

	began := time.Now()
	first := startConsumer(t, state.Addr, quick(), d.events)
	waitFor(t, "a failed delivery", func() bool { return d.attempts(t) >= 1 })
	second := startConsumer(t, state.Addr, quick(), d.events)
	drained(t, state.Client)

	if n := d.attempts(t); n != 5 {
		t.Errorf("%d deliveries, want 5", n)
	}
	if took := time.Since(began); took < 4*quick().ClaimAfter {
		t.Errorf("dropped after %s", took)
	}
	waitFor(t, "the drop", func() bool { return first.m.read().failed+second.m.read().failed == 1 })
}

// A missing partition that should exist does not drop anything, however long it
// takes, and the events are stored once it is there.
func TestWaitsForAMissingPartition(t *testing.T) {
	t.Parallel()
	d := newDatabase(t, testkit.Postgres(t))
	tomorrow := time.Now().UTC().AddDate(0, 0, 1)
	d.exec(t, "DROP TABLE access_events_"+tomorrow.Format("20060102"))
	state := testkit.RedisState(t)
	publish(t, state.Client, newEvents(5, func(e *store.Event) { e.At = e.At.AddDate(0, 0, 1) }))

	cfg := quick()
	cfg.MaxDeliveries = 1
	c := startConsumer(t, state.Addr, cfg, d.events)
	// Also shows that they do not hold back what comes after.
	waitFor(t, "a delivery", func() bool { return pending(state.Client) == 5 })
	publish(t, state.Client, newEvents(3, nil))
	waitFor(t, "the events of today", func() bool { return c.m.read().stored == 3 })
	time.Sleep(8 * cfg.ClaimAfter)
	if got := c.m.read(); got != (counts{stored: 3}) || length(t, state.Client) != 5 {
		t.Fatalf("counts = %+v, length = %d", got, length(t, state.Client))
	}

	d.createPartitions(t)
	drained(t, state.Client)
	if got := c.m.read(); got != (counts{stored: 8}) || d.rows(t) != 8 {
		t.Errorf("counts = %+v", got)
	}
}

// deliveries is how often Redis delivered the first pending message.
func deliveries(t *testing.T, client *goredis.Client) int {
	t.Helper()
	p, err := client.XPendingExt(t.Context(), &goredis.XPendingExtArgs{
		Stream: stream.Key, Group: group, Start: "-", End: "+", Count: 1,
	}).Result()
	if err != nil || len(p) == 0 {
		return 0
	}
	return int(p[0].RetryCount)
}

// AC-EVT-06: deliveries while the database does not answer do not count, and
// everything is stored when it returns.
func TestDropsNothingWhileTheDatabaseIsDown(t *testing.T) {
	t.Parallel()
	for name, outage := range map[string]func(*testing.T) (database, func()){
		"stopped": func(t *testing.T) (database, func()) {
			server := testkit.DedicatedPostgres(t)
			d := newDatabase(t, server.DB)
			server.Stop(t)
			return d, func() { server.Start(t) }
		},
		"paused": func(t *testing.T) (database, func()) {
			server := testkit.DedicatedPostgres(t)
			d := newDatabase(t, server.DB)
			server.Pause(t)
			return d, func() { server.Resume(t) }
		},
		"locked": func(t *testing.T) (database, func()) {
			d := newDatabase(t, testkit.Postgres(t))
			return d, d.lock(t)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, restore := outage(t)
			state := testkit.RedisState(t)
			publish(t, state.Client, newEvents(150, nil))
			c := startConsumer(t, state.Addr, quick(), d.events)

			waitFor(t, "more than 5 deliveries", func() bool { return deliveries(t, state.Client) > 6 })
			if got := c.m.read(); got != (counts{}) || length(t, state.Client) != 150 {
				t.Fatalf("counts = %+v, length = %d", got, length(t, state.Client))
			}
			if got := c.m.gauge(); got != 150 {
				t.Errorf("pending = %d, want 150", got)
			}
			if lines := strings.Count(c.logs.String(), "\n"); lines == 0 || lines > 10 {
				t.Errorf("%d lines logged:\n%s", lines, c.logs.String())
			}

			restore()
			drained(t, state.Client)
			// A commit whose answer was lost is counted as a duplicate.
			got := c.m.read()
			if got.malformed+got.noPartition+got.failed != 0 || got.stored+got.duplicate < 150 || d.rows(t) != 150 {
				t.Errorf("counts = %+v, rows = %d", got, d.rows(t))
			}
		})
	}
}

// The consumer goes on after redis-state was stopped, paused or emptied, or its
// group destroyed, and loses nothing that was published since.
func TestRedisStateOutages(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]func(*testing.T, testkit.DedicatedRedis){
		"stopped": func(t *testing.T, r testkit.DedicatedRedis) {
			r.Stop(t)
			time.Sleep(time.Second)
			r.Start(t)
		},
		"paused": func(t *testing.T, r testkit.DedicatedRedis) {
			r.Pause(t)
			time.Sleep(2 * time.Second)
			r.Resume(t)
		},
		"emptied": func(t *testing.T, r testkit.DedicatedRedis) {
			if err := r.Client.FlushAll(t.Context()).Err(); err != nil {
				t.Fatal(err)
			}
		},
		"group destroyed": func(t *testing.T, r testkit.DedicatedRedis) {
			if err := r.Client.XGroupDestroy(t.Context(), stream.Key, group).Err(); err != nil {
				t.Fatal(err)
			}
		},
		"stream deleted": func(t *testing.T, r testkit.DedicatedRedis) {
			if err := r.Client.Del(t.Context(), stream.Key).Err(); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := newDatabase(t, testkit.Postgres(t))
			state := testkit.DedicatedRedisState(t)
			c := startConsumer(t, state.Addr, quick(), d.events)
			publish(t, state.Client, newEvents(20, nil))
			drained(t, state.Client)

			test(t, state)
			// For a moment after a restart, the pool of the consumer still answers
			// with the error of its last dial. A batch that the other pool reads
			// meanwhile is not acknowledged, and is delivered again.
			waitFor(t, "the consumer to reach redis-state", func() bool {
				return c.client.Ping(t.Context()).Err() == nil
			})
			publish(t, state.Client, newEvents(20, nil))

			drained(t, state.Client)
			if got := c.m.read(); got != (counts{stored: 40}) || d.rows(t) != 40 {
				t.Errorf("counts = %+v, rows = %d", got, d.rows(t))
			}
			if lines := strings.Count(c.logs.String(), "\n"); lines > 10 {
				t.Errorf("%d lines logged:\n%s", lines, c.logs.String())
			}
		})
	}
}

// A redis-state past its memory limit, which takes no new event, is still
// drained.
func TestDrainsAFullRedisState(t *testing.T) {
	t.Parallel()
	d := newDatabase(t, testkit.Postgres(t))
	state := testkit.DedicatedRedisState(t)
	publish(t, state.Client, newEvents(10, nil))
	// The group exists first: creating it takes memory.
	if err := state.Client.XGroupCreate(t.Context(), stream.Key, group, "0").Err(); err != nil {
		t.Fatal(err)
	}
	if err := state.Client.ConfigSet(t.Context(), "maxmemory", "1").Err(); err != nil {
		t.Fatal(err)
	}
	startConsumer(t, state.Addr, quick(), d.events)
	drained(t, state.Client)
	if n := d.rows(t); n != 10 {
		t.Errorf("%d rows, want 10", n)
	}
}

// Two consumers share the stream, and every event is stored once.
func TestTwoConsumers(t *testing.T) {
	t.Parallel()
	d := newDatabase(t, testkit.Postgres(t))
	state := testkit.RedisState(t)
	cfg := quick()
	cfg.ClaimAfter = 30 * time.Second
	first := startConsumer(t, state.Addr, cfg, d.events)
	second := startConsumer(t, state.Addr, cfg, d.events)
	for range 20 {
		publish(t, state.Client, newEvents(500, nil))
	}
	drained(t, state.Client)
	waitFor(t, "the counts", func() bool { return first.m.read().stored+second.m.read().stored == 10_000 })
	if a, b := first.m.read(), second.m.read(); a.duplicate+b.duplicate != 0 || a.stored == 0 || b.stored == 0 {
		t.Errorf("counts = %+v and %+v", a, b)
	}
	if n := d.rows(t); n != 10_000 {
		t.Errorf("%d rows", n)
	}
}

// AC-EVT-05: a consumer that is only slow, in the insert or after it, has its
// messages taken over, and every event counts once.
func TestSlowConsumerTakenOver(t *testing.T) {
	t.Parallel()
	for name, slow := range map[string]func(*testing.T, database, consumer){
		"in the insert": func(t *testing.T, d database, _ consumer) {
			// Only the first attempt is slow.
			d.trigger(t, "slow", "IF nextval('attempts') = 1 THEN PERFORM pg_sleep(1.5); END IF;")
		},
		"before the acknowledgment": func(_ *testing.T, _ database, c consumer) {
			var once sync.Once
			c.beforeAck = func() { once.Do(func() { time.Sleep(1500 * time.Millisecond) }) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := newDatabase(t, testkit.Postgres(t))
			state := testkit.RedisState(t)
			first := prepare(t, state.Addr, quick(), d.events)
			slow(t, d, first)
			events := newEvents(1, func(e *store.Event) { e.Referrer = "slow" })
			publish(t, state.Client, append(events, newEvents(49, nil)...))
			first.run(t)
			waitFor(t, "a delivery", func() bool { return pending(state.Client) == 50 })
			second := startConsumer(t, state.Addr, quick(), d.events)

			drained(t, state.Client)
			waitFor(t, "both to finish", func() bool {
				a, b := first.m.read(), second.m.read()
				return a.stored+a.duplicate+b.stored+b.duplicate >= 100
			})
			a, b := first.m.read(), second.m.read()
			if a.stored+b.stored != 50 || d.rows(t) != 50 {
				t.Errorf("counts = %+v and %+v, rows = %d", a, b, d.rows(t))
			}
		})
	}
}

// kill ends a consumer as the end of its process would: nothing else reaches
// redis-state or the database.
func (c consumer) kill() { c.cancelWork() }

// AC-EVT-08, AC-EVT-05: a consumer that dies before the commit, or between the
// commit and the acknowledgment, leaves its messages to another, and every
// event counts once.
func TestAnotherFinishesForADeadConsumer(t *testing.T) {
	t.Parallel()
	t.Run("before the commit", func(t *testing.T) {
		t.Parallel()
		d := newDatabase(t, testkit.Postgres(t))
		state := testkit.RedisState(t)
		publish(t, state.Client, newEvents(50, nil))
		unlock := d.lock(t)
		dead := startConsumer(t, state.Addr, quick(), d.events)
		waitFor(t, "a delivery", func() bool { return pending(state.Client) == 50 })
		dead.kill()
		unlock()
		if n := d.rows(t); n != 0 || length(t, state.Client) != 50 {
			t.Fatalf("%d rows, %d in the stream", n, length(t, state.Client))
		}

		other := startConsumer(t, state.Addr, quick(), d.events)
		drained(t, state.Client)
		if got := other.m.read(); got != (counts{stored: 50}) || d.rows(t) != 50 {
			t.Errorf("counts = %+v", got)
		}
		// The dead one is removed, its messages taken over.
		waitFor(t, "one consumer", func() bool {
			consumers := state.Client.XInfoConsumers(t.Context(), stream.Key, group).Val()
			return len(consumers) == 1 && consumers[0].Name == other.name
		})
	})
	t.Run("between the commit and the acknowledgment", func(t *testing.T) {
		t.Parallel()
		d := newDatabase(t, testkit.Postgres(t))
		state := testkit.RedisState(t)
		publish(t, state.Client, newEvents(50, nil))
		dead := prepare(t, state.Addr, quick(), d.events)
		dead.beforeAck = dead.kill
		dead.run(t)
		waitFor(t, "a commit", func() bool { return dead.m.read().stored == 50 })
		if n := length(t, state.Client); n != 50 || pending(state.Client) != 50 {
			t.Fatalf("%d in the stream, %d pending", n, pending(state.Client))
		}

		other := startConsumer(t, state.Addr, quick(), d.events)
		drained(t, state.Client)
		waitFor(t, "the counts", func() bool { return other.m.read() == counts{duplicate: 50} })
		if n := d.rows(t); n != 50 {
			t.Errorf("%d rows, want 50", n)
		}
	})
}

// AC-OPS-07: a shutdown finishes the batch in progress, or leaves it within its
// time limit for another consumer.
func TestClose(t *testing.T) {
	t.Parallel()
	t.Run("finishes the batch", func(t *testing.T) {
		t.Parallel()
		d := newDatabase(t, testkit.Postgres(t))
		d.trigger(t, "slow", "PERFORM pg_sleep(1);")
		state := testkit.RedisState(t)
		publish(t, state.Client, newEvents(1, func(e *store.Event) { e.Referrer = "slow" }))
		c := startConsumer(t, state.Addr, quick(), d.events)
		waitFor(t, "a delivery", func() bool { return pending(state.Client) == 1 })

		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		c.Close(ctx)

		if got := c.m.read(); got != (counts{stored: 1}) || length(t, state.Client) != 0 {
			t.Errorf("counts = %+v, length = %d", got, length(t, state.Client))
		}
		if n := len(state.Client.XInfoConsumers(t.Context(), stream.Key, group).Val()); n != 0 {
			t.Errorf("%d consumers left", n)
		}
	})
	t.Run("leaves a blocked batch", func(t *testing.T) {
		t.Parallel()
		d := newDatabase(t, testkit.Postgres(t))
		state := testkit.RedisState(t)
		publish(t, state.Client, newEvents(5, nil))
		unlock := d.lock(t)
		c := startConsumer(t, state.Addr, quick(), d.events)
		waitFor(t, "a delivery", func() bool { return pending(state.Client) == 5 })

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		began := time.Now()
		c.Close(ctx)
		// Time is left to the caller, to close the pools.
		if took := time.Since(began); ctx.Err() != nil {
			t.Errorf("Close took %s, the whole of its limit", took)
		}
		unlock()
		if n := length(t, state.Client); n != 5 || pending(state.Client) != 5 {
			t.Fatalf("%d in the stream, %d pending", n, pending(state.Client))
		}
		// A consumer with pending messages is never removed.
		if n := len(state.Client.XInfoConsumers(t.Context(), stream.Key, group).Val()); n != 1 {
			t.Errorf("%d consumers, want 1", n)
		}
		startConsumer(t, state.Addr, quick(), d.events)
		drained(t, state.Client)
		if n := d.rows(t); n != 5 {
			t.Errorf("%d rows, want 5", n)
		}
	})
	t.Run("at once while idle", func(t *testing.T) {
		t.Parallel()
		d := newDatabase(t, testkit.Postgres(t))
		state := testkit.RedisState(t)
		cfg := quick()
		cfg.BatchWait = time.Second
		c := startConsumer(t, state.Addr, cfg, d.events)
		time.Sleep(200 * time.Millisecond)
		began := time.Now()
		c.Close(t.Context())
		if took := time.Since(began); took > 300*time.Millisecond {
			t.Errorf("Close took %s", took)
		}
	})
}

// Idle consumers are removed, unless something is pending on them, and messages
// deleted while pending are forgotten without being counted.
func TestConsumersAndDeletedMessages(t *testing.T) {
	t.Parallel()
	d := newDatabase(t, testkit.Postgres(t))
	state := testkit.RedisState(t)
	publish(t, state.Client, newEvents(2, nil))
	if err := state.Client.XGroupCreate(t.Context(), stream.Key, group, "0").Err(); err != nil {
		t.Fatal(err)
	}
	read, err := state.Client.XReadGroup(t.Context(), &goredis.XReadGroupArgs{
		Group: group, Consumer: "busy", Streams: []string{stream.Key, ">"}, Count: 2, Block: -1,
	}).Result()
	if err != nil {
		t.Fatal(err)
	}
	c := prepare(t, state.Addr, quick(), d.events)
	time.Sleep(3 * quick().ClaimAfter)
	if err := c.removeIdleConsumers(); err != nil {
		t.Fatal(err)
	}
	if n := pending(state.Client); n != 2 {
		t.Fatalf("%d pending, want 2", n)
	}

	for _, message := range read[0].Messages {
		if err := state.Client.XDel(t.Context(), stream.Key, message.ID).Err(); err != nil {
			t.Fatal(err)
		}
	}
	c.run(t)
	drained(t, state.Client)
	waitFor(t, "the busy consumer to go", func() bool {
		return len(state.Client.XInfoConsumers(t.Context(), stream.Key, group).Val()) == 1
	})
	if got := c.m.read(); got != (counts{}) {
		t.Errorf("counts = %+v", got)
	}
}

type unknown struct{}

func (*unknown) Error() string { return "secret" }

// Only what the database says about the data counts toward a drop.
func TestRefused(t *testing.T) {
	for code, want := range map[string]bool{
		"21000": true, "22001": true, "22021": true, "23514": true, "54000": true,
		"08006": false, "25006": false, "40001": false, "40P01": false, "42P01": false, "53100": false,
		"53300": false, "55P03": false, "57014": false, "57P01": false, "58030": false, "XX000": false,
	} {
		err := fmt.Errorf("insert events: %w", &pgconn.PgError{Code: code, Message: "secret"})
		if got := refused(err); got != want {
			t.Errorf("refused(%s) = %t, want %t", code, got, want)
		}
		if got := cause(err); got != "PostgreSQL error "+code {
			t.Errorf("cause = %q", got)
		}
	}
	for code, want := range map[string]bool{
		"P0001": true, "XX000": true, "42P01": true, "25006": true, "40P01": true, "55P03": true,
		"08006": false, "53100": false, "53300": false, "57014": false, "57P01": false, "58030": false,
	} {
		if got := answered(&pgconn.PgError{Code: code}); got != want {
			t.Errorf("answered(%s) = %t, want %t", code, got, want)
		}
	}
	if answered(context.DeadlineExceeded) || answered(store.ErrNoPartition) {
		t.Error("an error that the database did not answer is answered")
	}
	wrapped := fmt.Errorf("insert events: %w", &strconv.NumError{Err: errors.New("secret")})
	if got := cause(fmt.Errorf("x: %w", &unknown{})); got != "other error (*consume.unknown)" {
		t.Errorf("cause = %q", got)
	}
	if got := cause(wrapped); strings.Contains(got, "secret") {
		t.Errorf("cause = %q", got)
	}
	for _, err := range []error{
		context.DeadlineExceeded, context.Canceled, store.ErrNoPartition, errors.New("conn closed"),
	} {
		if refused(err) {
			t.Errorf("refused(%v)", err)
		}
	}
	if !refused(errPanic) {
		t.Error("a panic is not refused")
	}
}

// An error that the database answers, and that does not count toward a drop,
// leaves its group pending and holds nothing back: not the other groups of the
// batch, and not what is published after.
func TestUnlistedErrorHoldsNothingBack(t *testing.T) {
	t.Parallel()
	d := newDatabase(t, testkit.Postgres(t))
	d.trigger(t, "stuck", "RAISE EXCEPTION 'no';")
	state := testkit.RedisState(t)
	publish(t, state.Client, newEvents(5, nil))
	// The group of the later day is stored first.
	publish(t, state.Client, newEvents(1, func(e *store.Event) {
		e.At, e.Referrer = e.At.AddDate(0, 0, 1), "stuck"
	}))

	cfg := quick()
	cfg.ClaimAfter = 30 * time.Second
	began := time.Now()
	c := startConsumer(t, state.Addr, cfg, d.events)
	waitFor(t, "the other group", func() bool { return c.m.read().stored == 5 })
	publish(t, state.Client, newEvents(7, nil))
	waitFor(t, "the new events", func() bool { return c.m.read().stored == 12 })
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("stored after %s", took)
	}
	// Events are counted before they are acknowledged.
	waitFor(t, "only the stuck message pending", func() bool { return pending(state.Client) == 1 })
	if got := c.m.read(); got != (counts{stored: 12}) || pending(state.Client) != 1 || length(t, state.Client) != 1 {
		t.Errorf("counts = %+v, %d pending", got, pending(state.Client))
	}
	if n := state.Client.HLen(t.Context(), failuresKey).Val(); n != 0 {
		t.Errorf("%d counters of failures", n)
	}
	if !strings.Contains(c.logs.String(), "left pending") {
		t.Errorf("log:\n%s", c.logs.String())
	}
}

// proxy stands between a consumer and redis-state. It holds back every reply
// that carries events for delay, or for ever if delay is zero.
func proxy(t *testing.T, to string, delay time.Duration) (addr string, held <-chan struct{}) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	signal, ended := make(chan struct{}, 1), make(chan struct{})
	var mu sync.Mutex
	var open []net.Conn
	t.Cleanup(func() {
		close(ended)
		_ = listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range open {
			_ = conn.Close()
		}
	})
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", to)
			if err != nil {
				_ = client.Close()
				continue
			}
			mu.Lock()
			open = append(open, client, server)
			mu.Unlock()
			go func() {
				_, _ = io.Copy(server, client)
				_ = server.Close()
			}()
			go func() {
				defer func() { _ = client.Close() }()
				buffer := make([]byte, 64<<10)
				for {
					n, err := server.Read(buffer)
					if err != nil {
						return
					}
					if bytes.Contains(buffer[:n], []byte(secretReferrer)) {
						select {
						case signal <- struct{}{}:
						default:
						}
						if delay == 0 {
							<-ended
							return
						}
						time.Sleep(delay)
					}
					if _, err := client.Write(buffer[:n]); err != nil {
						return
					}
				}
			}()
		}
	}()
	return listener.Addr().String(), signal
}

// A reply that takes longer than the limit of a call is still waited for, so
// that what it delivered does not wait for ClaimAfter.
func TestWaitsForASlowDelivery(t *testing.T) {
	t.Parallel()
	d := newDatabase(t, testkit.Postgres(t))
	state := testkit.RedisState(t)
	addr, _ := proxy(t, state.Addr, 1500*time.Millisecond)
	if err := state.Client.XGroupCreateMkStream(t.Context(), stream.Key, group, "0").Err(); err != nil {
		t.Fatal(err)
	}
	publish(t, state.Client, newEvents(5, nil))

	cfg := quick()
	cfg.ClaimAfter = 30 * time.Second
	began := time.Now()
	c := startConsumer(t, addr, cfg, d.events)
	drained(t, state.Client)
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("stored after %s", took)
	}
	waitFor(t, "the counts", func() bool { return c.m.read() == counts{stored: 5} })
}

// AC-OPS-07: a read that no reply comes to does not delay a shutdown.
func TestCloseWhileAReadWaits(t *testing.T) {
	t.Parallel()
	d := newDatabase(t, testkit.Postgres(t))
	state := testkit.RedisState(t)
	addr, held := proxy(t, state.Addr, 0)
	// The connection of the gauge is not one of those that stop answering.
	publish(t, state.Client, newEvents(1, nil))
	if err := state.Client.XGroupCreate(t.Context(), stream.Key, group, "0").Err(); err != nil {
		t.Fatal(err)
	}
	c := prepare(t, addr, quick(), d.events)
	c.start()
	<-held

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	began := time.Now()
	c.Close(ctx)
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("Close took %s", took)
	}
}

// AC-EVT-06: two consumers that get the same bad messages count each drop once.
func TestTwoConsumersCountADropOnce(t *testing.T) {
	t.Parallel()
	d := newDatabase(t, testkit.Postgres(t))
	state := testkit.RedisState(t)
	first, second := prepare(t, state.Addr, quick(), d.events), prepare(t, state.Addr, quick(), d.events)
	publish(t, state.Client, newEvents(1, func(e *store.Event) { e.At = e.At.AddDate(0, 0, -40) }))
	if err := state.Client.XAdd(t.Context(), &goredis.XAddArgs{Stream: stream.Key, Values: []any{"v", "9"}}).Err(); err != nil {
		t.Fatal(err)
	}
	if err := first.createGroup(); err != nil {
		t.Fatal(err)
	}
	messages, err := first.read()
	if err != nil || len(messages) != 2 {
		t.Fatalf("read %d messages: %v", len(messages), err)
	}

	first.handle(messages, time.Now())
	second.handle(messages, time.Now())
	// A failure that comes after the message is gone leaves no counter.
	second.failed(messages[0].ID, errPanic)

	a, b := first.m.read(), second.m.read()
	if a != (counts{malformed: 1, noPartition: 1}) || b != (counts{}) {
		t.Errorf("counts = %+v and %+v", a, b)
	}
	drained(t, state.Client)
}

// A message that failed and then was stored leaves no counter behind.
func TestFailedThenStored(t *testing.T) {
	t.Parallel()
	d := newDatabase(t, testkit.Postgres(t))
	d.trigger(t, "once", "IF nextval('attempts') = 1 THEN RAISE check_violation; END IF;")
	state := testkit.RedisState(t)
	publish(t, state.Client, newEvents(1, func(e *store.Event) { e.Referrer = "once" }))
	c := startConsumer(t, state.Addr, quick(), d.events)
	waitFor(t, "the event", func() bool { return c.m.read().stored == 1 })
	drained(t, state.Client)
}

// A message that makes the storage panic is dropped as any that fails, and the
// log has where it panicked.
func TestPanicInTheStorage(t *testing.T) {
	t.Parallel()
	state := testkit.RedisState(t)
	publish(t, state.Client, newEvents(1, nil))
	// A store without a pool panics.
	c := startConsumer(t, state.Addr, quick(), store.New(nil))
	waitFor(t, "the drop", func() bool { return c.m.read().failed == 1 })
	drained(t, state.Client)
	if log := c.logs.String(); !strings.Contains(log, `"stack":"goroutine`) {
		t.Errorf("log:\n%s", log)
	}
}
