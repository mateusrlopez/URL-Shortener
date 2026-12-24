package store

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// noon is the clock of the tests, far from any change of day.
var noon = time.Date(2027, 3, 10, 12, 0, 0, 0, time.UTC)

// newStore returns a store on a new database, at noon, with the partitions of
// that day on. The pool runs its sessions in zone.
func newStore(t *testing.T, zone string) (*Store, *pgxpool.Pool) {
	t.Helper()
	db := testkit.Postgres(t)
	config, err := pgxpool.ParseConfig(db.DSN)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["timezone"] = zone
	config.MaxConns = 16
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := New(pool)
	s.now = func() time.Time { return noon }
	if _, err := s.CreatePartitions(t.Context()); err != nil {
		t.Fatalf("CreatePartitions: %v", err)
	}
	return s, pool
}

func id(n int) (id [16]byte) {
	binary.BigEndian.PutUint64(id[8:], uint64(n))
	return id
}

// event is the event n of a link, at its own instant of the day of noon.
func event(n, link int) Event {
	return Event{
		ID:     id(n),
		At:     noon.Add(time.Duration(n) * time.Millisecond),
		LinkID: links.ID(id(link)),
		IP:     netip.MustParseAddr("192.0.2.1"),
	}
}

func insert(t *testing.T, s *Store, want Result, events ...Event) {
	t.Helper()
	got, err := s.Insert(t.Context(), events)
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if got != want {
		t.Errorf("Insert = %+v, want %+v", got, want)
	}
}

func query[T any](t *testing.T, pool *pgxpool.Pool, sql string, args ...any) T {
	t.Helper()
	var value T
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&value); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return value
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func total(t *testing.T, pool *pgxpool.Pool, link int) (total int, last time.Time) {
	t.Helper()
	err := pool.QueryRow(t.Context(), "SELECT total, last_visit_at FROM link_totals WHERE link_id = $1",
		links.ID(id(link))).Scan(&total, &last)
	if err != nil {
		t.Fatalf("read the totals of link %d: %v", link, err)
	}
	return total, last.UTC()
}

// AC-EVT-02: what is received and what is extracted are stored side by side.
func TestInsertStoresRawAndExtractedValues(t *testing.T) {
	t.Parallel()
	s, pool := newStore(t, "UTC")

	full := event(1, 1)
	full.Referrer, full.UserAgent = "https://WWW.Example.com:443/a?b=c", safariIPhone
	bare := event(2, 1)
	bare.IP = netip.MustParseAddr("2001:db8:1:2:3:4:5:6")
	bot := event(3, 1)
	bot.Referrer, bot.UserAgent = "android-app://x", "curl/8.16.0"
	mapped := event(4, 1)
	mapped.IP = netip.MustParseAddr("::ffff:198.51.100.9")
	zoned := event(5, 1)
	zoned.IP = netip.MustParseAddr("fe80::1%eth0")
	noAddress := event(6, 1)
	noAddress.IP = netip.Addr{}
	insert(t, s, Result{Inserted: 6}, full, bare, bot, mapped, zoned, noAddress)

	for n, want := range map[int]string{
		1: "https://WWW.Example.com:443/a?b=c|" + safariIPhone + "|192.0.2.1|example.com|Safari|iOS|Mobile",
		2: "||2001:db8:1:2:3:4:5:6|-|-|-|-",
		3: "android-app://x|curl/8.16.0|192.0.2.1|-|-|-|-",
		4: "||198.51.100.9|-|-|-|-",
		5: "||fe80::1|-|-|-|-",
		6: "||-|-|-|-|-",
	} {
		got := query[string](t, pool, `SELECT concat_ws('|', referrer, user_agent, coalesce(host(ip), '-'),
			coalesce(referrer_domain, '-'), coalesce(browser, '-'), coalesce(os, '-'), coalesce(device, '-'))
			FROM access_events WHERE id = $1`, links.ID(id(n)))
		if got != want {
			t.Errorf("event %d = %q, want %q", n, got, want)
		}
	}
}

// One bad header never loses the others.
func TestInsertReplacesWhatTextCannotHold(t *testing.T) {
	t.Parallel()
	s, pool := newStore(t, "UTC")
	bad := event(1, 1)
	bad.Referrer = "https://example.com/\x00\xff\xfe"
	bad.UserAgent = "\x00curl\xc3"
	insert(t, s, Result{Inserted: 2}, bad, event(2, 1))

	got := query[string](t, pool, "SELECT referrer || '|' || user_agent FROM access_events WHERE id = $1", links.ID(id(1)))
	if want := "https://example.com/\uFFFD\uFFFD|\uFFFDcurl\uFFFD"; got != want {
		t.Errorf("stored %q, want %q", got, want)
	}
}

// AC-EVT-05 (partial): an event delivered more than once is counted once.
func TestInsertCountsAnEventOnce(t *testing.T) {
	t.Parallel()
	s, pool := newStore(t, "UTC")
	// A time with nanoseconds, which PostgreSQL does not keep.
	nanos := event(1, 1)
	nanos.At = noon.Add(999 * time.Nanosecond)
	batch := []Event{nanos, event(2, 1), event(3, 2), nanos}

	insert(t, s, Result{Inserted: 3, Duplicates: 1}, batch...)
	insert(t, s, Result{Duplicates: 4}, batch...)
	// A delivery that went through a serialization in microseconds, in another
	// time zone, is the same event.
	again := nanos
	again.At = time.UnixMicro(nanos.At.UnixMicro()).In(time.FixedZone("x", 3600))
	insert(t, s, Result{Duplicates: 1}, again)
	// Part new, part old: only the new one is added.
	insert(t, s, Result{Inserted: 1, Duplicates: 1}, event(2, 1), event(4, 1))

	if n, _ := total(t, pool, 1); n != 3 {
		t.Errorf("total of link 1 = %d, want 3", n)
	}
	if n, _ := total(t, pool, 2); n != 1 {
		t.Errorf("total of link 2 = %d, want 1", n)
	}
	if n := query[int](t, pool, "SELECT count(*) FROM access_events"); n != 4 {
		t.Errorf("%d events, want 4", n)
	}
}

func TestInsertNeverMovesTheLastVisitBack(t *testing.T) {
	t.Parallel()
	s, pool := newStore(t, "UTC")
	insert(t, s, Result{Inserted: 2}, event(500, 1), event(100, 1))
	insert(t, s, Result{Inserted: 1}, event(200, 1))

	if n, last := total(t, pool, 1); n != 3 || !last.Equal(event(500, 1).At) {
		t.Errorf("total %d, last visit %s; want 3 and %s", n, last, event(500, 1).At)
	}
	insert(t, s, Result{Inserted: 1}, event(900, 1))
	if _, last := total(t, pool, 1); !last.Equal(event(900, 1).At) {
		t.Errorf("last visit %s, want %s", last, event(900, 1).At)
	}
}

// AC-EVT-05 (partial): overlapping batches delivered at the same time, with
// events and links in different orders, count each event once and do not
// deadlock.
func TestInsertOverlappingBatchesAtOnce(t *testing.T) {
	t.Parallel()
	s, pool := newStore(t, "UTC")
	const events, linkCount, workers, rounds = 600, 40, 12, 8
	all := make([]Event, events)
	for i := range all {
		all[i] = event(i, i%linkCount)
	}

	var (
		group    sync.WaitGroup
		mu       sync.Mutex
		inserted int
		seen     = map[int]bool{}
	)
	for worker := range workers {
		group.Go(func() {
			random := rand.New(rand.NewPCG(uint64(worker), 1))
			for range rounds {
				batch := make([]Event, 0, 300)
				var picked []int
				for range 300 {
					i := random.IntN(events)
					picked = append(picked, i)
					batch = append(batch, all[i])
				}
				result, err := s.Insert(t.Context(), batch)
				if err != nil {
					t.Errorf("Insert: %v", err)
					return
				}
				mu.Lock()
				inserted += result.Inserted
				for _, i := range picked {
					seen[i] = true
				}
				mu.Unlock()
			}
		})
	}
	group.Wait()

	want := make([]int, linkCount)
	for i := range seen {
		want[i%linkCount]++
	}
	if inserted != len(seen) {
		t.Errorf("%d inserted, want %d", inserted, len(seen))
	}
	for link := range linkCount {
		if n, _ := total(t, pool, link); n != want[link] {
			t.Errorf("total of link %d = %d, want %d", link, n, want[link])
		}
	}
}

// Every batch takes its locks in one order: events by primary key, then totals
// by link ID. Concurrency alone shows it only by chance, so triggers record the
// order in which the rows are written.
func TestInsertWritesInOneOrder(t *testing.T) {
	t.Parallel()
	s, pool := newStore(t, "UTC")
	exec(t, pool, `CREATE TABLE written (n bigserial, source text, key text);
		CREATE FUNCTION record_event() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO written (source, key) VALUES ('events', extract(epoch FROM NEW.occurred_at)::text || NEW.id);
			RETURN NEW;
		END $$;
		CREATE FUNCTION record_total() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO written (source, key) VALUES ('totals', NEW.link_id::text);
			RETURN NEW;
		END $$;
		CREATE TRIGGER record BEFORE INSERT ON access_events FOR EACH ROW EXECUTE FUNCTION record_event();
		CREATE TRIGGER record BEFORE INSERT ON link_totals FOR EACH ROW EXECUTE FUNCTION record_total()`)

	batch := make([]Event, 200)
	for i, n := range rand.New(rand.NewPCG(1, 2)).Perm(len(batch)) {
		batch[i] = event(n, (n*37)%50)
	}
	insert(t, s, Result{Inserted: 200}, batch...)

	for _, source := range []string{"events", "totals"} {
		keys := query[[]string](t, pool, "SELECT array_agg(key ORDER BY n) FROM written WHERE source = $1", source)
		if !slices.IsSorted(keys) {
			t.Errorf("the %s are not written in order", source)
		}
	}
	// Every event before the first total.
	if query[bool](t, pool, `SELECT max(n) FILTER (WHERE source = 'events') > min(n) FILTER (WHERE source = 'totals')
		FROM written`) {
		t.Error("a total was locked before the last event")
	}
}

// A failure after the events are written leaves neither events nor totals.
func TestInsertIsAllOrNothing(t *testing.T) {
	t.Parallel()
	s, pool := newStore(t, "UTC")
	insert(t, s, Result{Inserted: 1}, event(1, 1))
	// The second link by ID fails, after the first one was added up.
	exec(t, pool, `CREATE FUNCTION fail() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.link_id = '00000000-0000-0000-0000-000000000002' THEN RAISE 'broken on purpose'; END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER fail BEFORE INSERT ON link_totals FOR EACH ROW EXECUTE FUNCTION fail()`)

	private := event(3, 2)
	private.Referrer, private.UserAgent = "https://private-referrer.example/", "private-agent"
	result, err := s.Insert(t.Context(), []Event{event(2, 1), private})

	if err == nil || result != (Result{}) {
		t.Fatalf("Insert = %+v, %v; want an error", result, err)
	}
	for _, secret := range []string{"private-", "192.0.2.1"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error carries %q: %v", secret, err)
		}
	}
	if n := query[int](t, pool, "SELECT count(*) FROM access_events"); n != 1 {
		t.Errorf("%d events, want 1", n)
	}
	if n, last := total(t, pool, 1); n != 1 || !last.Equal(event(1, 1).At) {
		t.Errorf("total %d at %s, want the first event alone", n, last)
	}
}

// Events go to the partition of their UTC day, whatever the time zone of the
// session and of the value.
func TestInsertUsesTheUTCDay(t *testing.T) {
	t.Parallel()
	for _, zone := range []string{"Pacific/Kiritimati", "America/Sao_Paulo"} {
		t.Run(zone, func(t *testing.T) {
			t.Parallel()
			s, pool := newStore(t, zone)
			if got := query[string](t, s.pool, "SHOW timezone"); got != zone {
				t.Fatalf("session time zone = %q", got)
			}
			midnight := time.Date(2027, 3, 11, 0, 0, 0, 0, time.UTC)
			local := time.FixedZone("local", -3*3600)
			before, at, last := event(1, 1), event(2, 1), event(3, 1)
			before.At = midnight.Add(-time.Microsecond).In(local)
			at.At = midnight.In(local)
			// Under a microsecond before midnight: cut, not rounded into it.
			last.At = midnight.Add(-time.Nanosecond)
			insert(t, s, Result{Inserted: 3}, before, at, last)

			for n, want := range map[int]string{1: "access_events_20270310", 2: "access_events_20270311", 3: "access_events_20270310"} {
				got := query[string](t, pool, "SELECT tableoid::regclass::text FROM access_events WHERE id = $1", links.ID(id(n)))
				if got != want {
					t.Errorf("event %d is in %s, want %s", n, got, want)
				}
			}
		})
	}
}

// An event of a day that has no partition and will not get one is left out and
// counted, and the rest of its batch is stored.
func TestInsertWithoutAPartition(t *testing.T) {
	t.Parallel()
	s, pool := newStore(t, "UTC")
	old, far, zero := event(1, 1), event(2, 1), event(3, 1)
	old.At = noon.AddDate(0, 0, -1)
	far.At = noon.AddDate(0, 0, daysAhead+1)
	zero.At = time.Time{}

	insert(t, s, Result{Inserted: 1, NoPartition: 3}, old, far, zero, event(4, 1))
	insert(t, s, Result{NoPartition: 1}, old)
	if n, _ := total(t, pool, 1); n != 1 {
		t.Errorf("total = %d, want 1", n)
	}

	// An old day that still has its partition takes events.
	s.now = func() time.Time { return noon.AddDate(0, 0, 20) }
	insert(t, s, Result{Inserted: 1}, event(5, 1))
}

// A current day without a partition is a failure to try again, not a drop.
func TestInsertWaitsForAPartitionOnItsWay(t *testing.T) {
	t.Parallel()
	s, pool := newStore(t, "UTC")
	s.now = func() time.Time { return noon.AddDate(0, 0, 1) }
	late := event(2, 1)
	late.At = noon.AddDate(0, 0, daysAhead+1)

	result, err := s.Insert(t.Context(), []Event{event(1, 1), late})

	if !errors.Is(err, ErrNoPartition) || result != (Result{}) {
		t.Fatalf("Insert = %+v, %v; want ErrNoPartition", result, err)
	}
	if n := query[int](t, pool, "SELECT count(*) FROM access_events"); n != 0 {
		t.Errorf("%d events stored, want none", n)
	}
	if _, err := s.CreatePartitions(t.Context()); err != nil {
		t.Fatal(err)
	}
	insert(t, s, Result{Inserted: 2}, event(1, 1), late)
}

// Today's partition is missing only until it is created, so its events are kept
// for another delivery and never counted as dropped.
func TestInsertWithoutTodaysPartition(t *testing.T) {
	t.Parallel()
	s, pool := newStore(t, "UTC")
	exec(t, pool, "DROP TABLE "+partitionName(day(noon)))
	yesterday := event(2, 1)
	yesterday.At = noon.AddDate(0, 0, -1)

	result, err := s.Insert(t.Context(), []Event{yesterday, event(1, 1)})

	if !errors.Is(err, ErrNoPartition) || result != (Result{}) {
		t.Fatalf("Insert = %+v, %v; want ErrNoPartition", result, err)
	}
	if n := query[int](t, pool, "SELECT count(*) FROM access_events"); n != 0 {
		t.Errorf("%d events stored, want none", n)
	}
	if n := query[int](t, pool, "SELECT count(*) FROM link_totals"); n != 0 {
		t.Errorf("%d totals stored, want none", n)
	}
}

// A creation that fails halfway keeps neither the advisory lock nor its
// connection, so that the next one, of any instance, goes through.
func TestFailedCreationReleasesTheLock(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	// A table that is not a partition, under the name of one.
	taken := partitionName(day(noon).AddDate(0, 0, 3))
	exec(t, db.Pool, "CREATE TABLE "+taken+" ()")
	failing := New(db.Pool)
	failing.now = func() time.Time { return noon }

	if _, err := failing.CreatePartitions(t.Context()); err == nil {
		t.Fatal("CreatePartitions over a taken name succeeded")
	}

	if n := db.Pool.Stat().AcquiredConns(); n != 0 {
		t.Errorf("%d connections still held after the failure", n)
	}
	// Another pool, as another instance has, whose session cannot reenter a
	// lock of the first.
	other, err := pgxpool.New(t.Context(), db.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Exec(t.Context(), "DROP TABLE "+taken); err != nil {
		t.Fatal(err)
	}
	next := New(other)
	next.now = failing.now
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if created, err := next.CreatePartitions(ctx); err != nil || created != 8 {
		t.Errorf("CreatePartitions = %d, %v; want 8", created, err)
	}
}

func TestInsertEmptyBatch(t *testing.T) {
	t.Parallel()
	insert(t, New(nil), Result{})
}

// The time of a batch of the size the consumer takes, reported for information.
func TestInsertBatchOfAThousand(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t, "UTC")
	var times []time.Duration
	for round := range 5 {
		batch := make([]Event, 1000)
		for i := range batch {
			batch[i] = event(round*1000+i, i%200)
			batch[i].Referrer, batch[i].UserAgent = "https://www.example.com/a/page", chromeWindows
		}
		began := time.Now()
		insert(t, s, Result{Inserted: 1000}, batch...)
		times = append(times, time.Since(began))
	}
	slices.Sort(times)
	t.Logf("a batch of 1,000: median %s of %v", times[len(times)/2], times)
}

// AC-OPS-09 (partial): partitions from today to 7 days ahead, once, also when
// several callers create them at the same time.
func TestCreatePartitions(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	// Late in the day in a zone where it is already tomorrow.
	clock := func() time.Time {
		return time.Date(2027, 3, 11, 12, 0, 0, 0, time.FixedZone("ahead", 14*3600))
	}
	var group sync.WaitGroup
	var mu sync.Mutex
	created := 0
	for range 4 {
		group.Go(func() {
			s := New(db.Pool)
			s.now = clock
			n, err := s.CreatePartitions(t.Context())
			if err != nil {
				t.Errorf("CreatePartitions: %v", err)
			}
			mu.Lock()
			created += n
			mu.Unlock()
		})
	}
	group.Wait()

	if created != 8 {
		t.Errorf("created %d partitions, want 8", created)
	}
	exec(t, db.Pool, "SET timezone = 'UTC'")
	got := query[string](t, db.Pool, `SELECT string_agg(c.relname || ' ' || pg_get_expr(c.relpartbound, c.oid), E'\n' ORDER BY c.relname)
		FROM pg_inherits AS i JOIN pg_class AS c ON c.oid = i.inhrelid WHERE i.inhparent = 'access_events'::regclass`)
	lines := strings.Split(got, "\n")
	first := "access_events_20270310 FOR VALUES FROM ('2027-03-10 00:00:00+00') TO ('2027-03-11 00:00:00+00')"
	last := "access_events_20270317 FOR VALUES FROM ('2027-03-17 00:00:00+00') TO ('2027-03-18 00:00:00+00')"
	if len(lines) != 8 || lines[0] != first || lines[7] != last {
		t.Errorf("partitions:\n%s", got)
	}
	// Each partition has the primary key and the index of the parent.
	if n := query[int](t, db.Pool, `SELECT count(*) FROM pg_indexes WHERE tablename LIKE 'access\_events\_%'`); n != 16 {
		t.Errorf("%d indexes on the partitions, want 16", n)
	}
}

// Whoever creates partitions waits for the holder of the advisory lock.
func TestCreatePartitionsTakesTheLock(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	holder, err := db.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(context.Background()) }()
	if _, err := holder.Exec(t.Context(), "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", partitionLock); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := New(db.Pool).CreatePartitions(t.Context())
		done <- err
	}()

	for deadline := time.Now().Add(10 * time.Second); query[int](t, db.Pool,
		`SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
		AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`) == 0; time.Sleep(10 * time.Millisecond) {
		select {
		case err := <-done:
			t.Fatalf("CreatePartitions did not wait for the lock: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("nobody waits for the lock")
		}
	}
	if err := holder.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Errorf("CreatePartitions: %v", err)
	}
}

// Creating a partition does not wait for an insert under way, and so does not
// make the next ones wait either.
func TestCreatePartitionsLetsInsertsThrough(t *testing.T) {
	t.Parallel()
	s, pool := newStore(t, "UTC")
	writing, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writing.Rollback(context.Background()) }()
	if _, err := writing.Exec(t.Context(), `INSERT INTO access_events (occurred_at, id, link_id, referrer, user_agent)
		VALUES ($1, uuidv7(), uuidv7(), '', '')`, noon); err != nil {
		t.Fatal(err)
	}

	s.now = func() time.Time { return noon.AddDate(0, 0, 1) }
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if created, err := s.CreatePartitions(ctx); err != nil || created != 1 {
		t.Fatalf("CreatePartitions = %d, %v; want 1 while an insert is open", created, err)
	}
}

// syncBuffer is a log that is read while it is written.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// The retries go on while the database is down, write one line, and succeed
// once it is back.
func TestCreatePartitionsRetriesUntilTheDatabaseReturns(t *testing.T) {
	t.Parallel()
	db := testkit.DedicatedPostgres(t)
	db.Stop(t)
	var log syncBuffer
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		defer close(done)
		New(db.Pool).createUntilDone(ctx, slog.New(slog.NewTextHandler(&log, nil)), time.Millisecond, 10*time.Millisecond)
	}()
	waitFor(t, "a failure", func() bool { return strings.Contains(log.String(), "retrying") })
	time.Sleep(200 * time.Millisecond)

	db.Start(t)

	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatal("no success after the database returned")
	}
	if n := strings.Count(log.String(), "retrying"); n != 1 {
		t.Errorf("%d lines about failures, want 1:\n%s", n, log.String())
	}
	if !strings.Contains(log.String(), "event partitions ready") {
		t.Errorf("no line about the success:\n%s", log.String())
	}
	if n := query[int](t, db.Pool, "SELECT count(*) FROM pg_inherits WHERE inhparent = 'access_events'::regclass"); n != 8 {
		t.Errorf("%d partitions, want 8", n)
	}
}

// stop ends the retries and returns when they are over.
func TestStopWhileRetrying(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), "postgres://user@127.0.0.1:1/name?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var log syncBuffer
	stop := New(pool).CreatePartitionsInBackground(t.Context(), slog.New(slog.NewTextHandler(&log, nil)))
	waitFor(t, "a failure", func() bool { return strings.Contains(log.String(), "retrying") })

	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("stop did not return")
	}
}

// blockingWriter holds back whoever writes to it until release is closed.
type blockingWriter struct {
	writing chan struct{}
	release chan struct{}
}

func (w blockingWriter) Write(p []byte) (int, error) {
	w.writing <- struct{}{}
	<-w.release
	return len(p), nil
}

// stop returns only when the work in the background is over, so that the caller
// may close the pool.
func TestStopWaitsForTheWorkToEnd(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), "postgres://user@127.0.0.1:1/name?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	w := blockingWriter{writing: make(chan struct{}, 1), release: make(chan struct{})}
	stop := New(pool).CreatePartitionsInBackground(t.Context(), slog.New(slog.NewTextHandler(w, nil)))
	// The work is now in the middle of writing about its first failure.
	<-w.writing

	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()

	select {
	case <-stopped:
		t.Error("stop returned while the work was still running")
	case <-time.After(200 * time.Millisecond):
	}
	close(w.release)
	<-stopped
}
