package retention

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// noon is the clock of the tests. It is in the past, so that the store, which
// has the real clock, never takes a day of the tests for one that is on its way.
var noon = time.Date(2020, 3, 10, 12, 0, 0, 0, time.UTC)

func dayOf(offset int) time.Time {
	return time.Date(2020, 3, 10+offset, 0, 0, 0, 0, time.UTC)
}

func partitionOf(offset int) string {
	return "access_events_" + dayOf(offset).Format("20060102")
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

// env is a database with a routine at a controlled clock.
type env struct {
	*routine
	pool  *pgxpool.Pool
	dsn   string
	log   *syncBuffer
	clock atomic.Pointer[time.Time]
}

func (e *env) set(now time.Time) { e.clock.Store(&now) }

// newPool is a pool as an instance has, of 4 connections, in a time zone.
func newPool(t *testing.T, dsn, zone string) *pgxpool.Pool {
	t.Helper()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["timezone"] = zone
	config.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func newRoutine(pool *pgxpool.Pool, log *syncBuffer, now func() time.Time) *routine {
	return &routine{events: store.New(pool), interval: time.Hour, now: now,
		logger: slog.New(slog.NewTextHandler(log, nil))}
}

// newEnv returns a routine on a new database, at noon, that has not run.
func newEnv(t *testing.T, zone string) *env {
	t.Helper()
	db := testkit.Postgres(t)
	e := &env{pool: newPool(t, db.DSN, zone), dsn: db.DSN, log: &syncBuffer{}}
	e.set(noon)
	e.routine = newRoutine(e.pool, e.log, func() time.Time { return *e.clock.Load() })
	return e
}

func (e *env) mustRun(t *testing.T) {
	t.Helper()
	if err := e.run(t.Context()); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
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

// addPartition makes the partition of the day at offset days from noon.
func (e *env) addPartition(t *testing.T, offset int) {
	t.Helper()
	exec(t, e.pool, "CREATE TABLE "+partitionOf(offset)+" PARTITION OF access_events FOR VALUES FROM ('"+
		dayOf(offset).Format(time.RFC3339)+"') TO ('"+dayOf(offset+1).Format(time.RFC3339)+"')")
}

func (e *env) partitions(t *testing.T) []string {
	t.Helper()
	return query[[]string](t, e.pool, `SELECT coalesce(array_agg(c.relname::text ORDER BY c.relname), '{}')
		FROM pg_inherits AS i JOIN pg_class AS c ON c.oid = i.inhrelid WHERE i.inhparent = 'access_events'::regclass`)
}

// wantPartitions checks that the partitions are those of the days from first to
// last, offsets from noon, and others.
func (e *env) wantPartitions(t *testing.T, first, last int, others ...string) {
	t.Helper()
	want := slices.Clone(others)
	for offset := first; offset <= last; offset++ {
		want = append(want, partitionOf(offset))
	}
	slices.Sort(want)
	if got := e.partitions(t); !slices.Equal(got, want) {
		t.Errorf("partitions = %v, want %v", got, want)
	}
}

func event(n int, at time.Time) store.Event {
	var id, link [16]byte
	binary.BigEndian.PutUint64(id[8:], uint64(n))
	link[15] = byte(n % 3)
	return store.Event{ID: id, At: at, LinkID: links.ID(link), IP: netip.MustParseAddr("192.0.2.1")}
}

func (e *env) insert(t *testing.T, want store.Result, events ...store.Event) {
	t.Helper()
	got, err := e.events.Insert(t.Context(), events)
	if err != nil || got != want {
		t.Errorf("Insert = %+v, %v; want %+v", got, err, want)
	}
}

// totals is every total and last visit, in one line.
func (e *env) totals(t *testing.T) string {
	t.Helper()
	return query[string](t, e.pool, `SELECT coalesce(string_agg(link_id::text || ' ' || total || ' ' ||
		extract(epoch FROM last_visit_at), ', ' ORDER BY link_id), '') FROM link_totals`)
}

// AC-EVT-09: a partition stays until the end of its day plus 30 days, and goes
// at that instant.
func TestExpired(t *testing.T) {
	day := dayOf(0)
	end := dayOf(31)
	ahead := time.FixedZone("ahead", 14*3600)
	for now, want := range map[time.Time]bool{
		day:                                  false,
		end.Add(-time.Microsecond):           false,
		end.Add(-time.Microsecond).In(ahead): false,
		end:                                  true,
		end.In(ahead):                        true,
		end.Add(time.Microsecond):            true,
	} {
		if got := expired(day, now); got != want {
			t.Errorf("expired at %s = %v, want %v", now, got, want)
		}
	}
}

// AC-EVT-09: an event of the last instant of a day is kept for its whole 30
// days, and the first of a day is gone at most 1 day later than 30.
func TestRemovesAtTheBoundary(t *testing.T) {
	t.Parallel()
	for _, zone := range []string{"UTC", "Pacific/Kiritimati", "America/Sao_Paulo"} {
		t.Run(zone, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t, zone)
			e.mustRun(t)
			first, last := event(1, dayOf(0)), event(2, dayOf(1).Add(-time.Microsecond))
			e.insert(t, store.Result{Inserted: 2}, first, last)

			// Exactly 30 days after the last one.
			e.set(last.At.Add(keep))
			e.mustRun(t)
			if n := query[int](t, e.pool, "SELECT count(*) FROM access_events"); n != 2 {
				t.Fatalf("%d events 30 days after the last one, want 2", n)
			}

			e.set(dayOf(1).Add(keep))
			if age := e.now().Sub(first.At); age > keep+24*time.Hour {
				t.Fatalf("the first event is removed after %s", age)
			}
			e.mustRun(t)
			if n := query[int](t, e.pool, "SELECT count(*) FROM access_events"); n != 0 {
				t.Errorf("%d events left at the boundary, want none", n)
			}
			if slices.Contains(e.partitions(t), partitionOf(0)) {
				t.Error("the partition is still there")
			}
		})
	}
}

// AC-EVT-09, AC-EVT-10: after days with every instance off, one run removes all
// that expired and creates what is missing. Totals and last visit stay, and an
// event delivered again is not counted again.
func TestOneRunCatchesUp(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "UTC")
	e.mustRun(t)
	var events []store.Event
	for offset := range 8 {
		events = append(events, event(offset, dayOf(offset).Add(time.Hour)))
	}
	e.insert(t, store.Result{Inserted: 8}, events...)
	before := e.totals(t)

	// 40 days later, the days up to 9 have expired.
	e.set(noon.AddDate(0, 0, 40))
	e.mustRun(t)

	e.wantPartitions(t, 40, 47)
	if after := e.totals(t); after != before {
		t.Errorf("totals = %s, want %s", after, before)
	}
	e.insert(t, store.Result{NoPartition: 8}, events...)
	if after := e.totals(t); after != before {
		t.Errorf("totals after a redelivery = %s, want %s", after, before)
	}
	log := e.log.String()
	for _, want := range []string{
		`msg="event partitions created" days="[2020-04-19 2020-04-20 `,
		`msg="event partitions removed" days="[2020-03-10 2020-03-11 2020-03-12 2020-03-13 2020-03-14 2020-03-15 2020-03-16 2020-03-17]"`,
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the log misses %s:\n%s", want, log)
		}
	}
}

// What is not a partition with the name and the range of a day is left alone and
// reported, once in a while.
func TestLeavesAloneWhatIsNotAPartitionOfADay(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "UTC")
	for _, statement := range []string{
		// Similar names that are no partitions.
		"CREATE TABLE access_events_20200101 (n int)",
		"CREATE TABLE access_events_20200102_backup (LIKE access_events)",
		// An expected name with another range, and an unexpected name.
		"CREATE TABLE access_events_20200103 PARTITION OF access_events FOR VALUES FROM ('2020-01-04 00:00Z') TO ('2020-01-05 00:00Z')",
		"CREATE TABLE access_events_archive PARTITION OF access_events FOR VALUES FROM ('2019-01-01 00:00Z') TO ('2020-01-01 00:00Z')",
		// A partition of another table, with the name and range of a day.
		"CREATE TABLE other (occurred_at timestamptz) PARTITION BY RANGE (occurred_at)",
		"CREATE TABLE access_events_20200106 PARTITION OF other FOR VALUES FROM ('2020-01-06 00:00Z') TO ('2020-01-07 00:00Z')",
	} {
		exec(t, e.pool, statement)
	}

	e.mustRun(t)
	e.mustRun(t)

	e.wantPartitions(t, 0, 7, "access_events_20200103", "access_events_archive")
	for _, table := range []string{"access_events_20200101", "access_events_20200102_backup", "access_events_20200106"} {
		if !query[bool](t, e.pool, "SELECT to_regclass($1) IS NOT NULL", table) {
			t.Errorf("%s was removed", table)
		}
	}
	log := e.log.String()
	if n := strings.Count(log, "left alone"); n != 1 {
		t.Errorf("%d lines about what was left alone, want 1:\n%s", n, log)
	}
	if !strings.Contains(log, `partitions="[access_events_20200103 access_events_archive]" count=2`) {
		t.Errorf("the log does not name them:\n%s", log)
	}
	e.leftAloneReported = time.Now().Add(-reportEvery)
	e.mustRun(t)
	if n := strings.Count(e.log.String(), "left alone"); n != 2 {
		t.Errorf("%d lines after a while, want 2", n)
	}
}

// One partition that cannot be removed or created does not stop the others.
func TestOneFailureDoesNotStopTheRest(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "UTC")
	for offset := -40; offset <= -38; offset++ {
		e.addPartition(t, offset)
	}
	// The oldest has a view that depends on it, and the name of the second day
	// to create is taken.
	exec(t, e.pool, "CREATE VIEW held AS SELECT * FROM "+partitionOf(-40))
	exec(t, e.pool, "CREATE TABLE "+partitionOf(1)+" ()")

	err := e.run(t.Context())

	for _, name := range []string{partitionOf(-40), partitionOf(1)} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("run = %v, want a failure about %s", err, name)
		}
	}
	e.wantPartitions(t, 2, 7, partitionOf(-40), partitionOf(0))

	exec(t, e.pool, "DROP VIEW held")
	exec(t, e.pool, "DROP TABLE "+partitionOf(1))
	e.mustRun(t)
	e.wantPartitions(t, 0, 7)
}

// AC-EVT-09, AC-EVT-10, AC-OPS-09: runs of two instances at once remove only
// what expired, each partition once, with no error, and change no total.
func TestConcurrentRuns(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "UTC")
	e.mustRun(t)
	exec(t, e.pool, `CREATE TABLE dropped (name text);
		CREATE FUNCTION record_drop() RETURNS event_trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO dropped SELECT object_name FROM pg_event_trigger_dropped_objects()
				WHERE object_type = 'table';
		END $$;
		CREATE EVENT TRIGGER record_drop ON sql_drop EXECUTE FUNCTION record_drop()`)
	const rounds = 30
	pools := []*pgxpool.Pool{e.pool, newPool(t, e.dsn, "America/Sao_Paulo")}
	for offset := 8; offset <= rounds; offset++ {
		e.addPartition(t, offset)
	}

	for round := range rounds {
		now := noon.AddDate(0, 0, 31+round)
		// The day that expires now, and the one before it, if there is one.
		e.insert(t, store.Result{Inserted: 1}, event(round, dayOf(round).Add(time.Hour)))
		before := e.totals(t)

		var group sync.WaitGroup
		for _, pool := range pools {
			group.Go(func() {
				r := newRoutine(pool, e.log, func() time.Time { return now })
				if err := r.run(t.Context()); err != nil && !errors.Is(err, store.ErrPartitionsBusy) {
					t.Errorf("run: %v", err)
				}
			})
		}
		group.Wait()

		if after := e.totals(t); after != before {
			t.Fatalf("totals = %s, want %s", after, before)
		}
		if names := e.partitions(t); names[0] != partitionOf(round+1) {
			t.Fatalf("round %d: the oldest partition is %s, want %s", round, names[0], partitionOf(round+1))
		}
	}

	if twice := query[int](t, e.pool, "SELECT count(*) - count(DISTINCT name) FROM dropped"); twice != 0 {
		t.Errorf("%d partitions removed twice", twice)
	}
	if got := query[int](t, e.pool, "SELECT count(*) FROM dropped WHERE name ~ '^access_events_[0-9]{8}$'"); got != rounds {
		t.Errorf("%d partitions removed, want %d", got, rounds)
	}
}

// A long read holds the removal back: it gives up quickly, without making the
// inserts wait, and a later run removes the partition.
func TestLongReadDoesNotBlockTheInserts(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "UTC")
	e.mustRun(t)
	e.addPartition(t, -40)
	e.addPartition(t, -39)

	reader, err := e.pool.BeginTx(t.Context(), pgx.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Rollback(context.Background()) }()
	if _, err := reader.Exec(t.Context(), "SELECT count(*) FROM access_events"); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	var slowest time.Duration
	var inserted int
	var group sync.WaitGroup
	group.Go(func() {
		for n := 0; ; n++ {
			began := time.Now()
			result, err := e.events.Insert(context.Background(), []store.Event{event(n, noon)})
			if err != nil || result.Inserted != 1 {
				t.Errorf("Insert = %+v, %v", result, err)
				return
			}
			inserted, slowest = n+1, max(slowest, time.Since(began))
			select {
			case <-stop:
				return
			default:
			}
		}
	})

	var runs []time.Duration
	for range 5 {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		began := time.Now()
		err := e.run(ctx)
		runs = append(runs, time.Since(began))
		cancel()
		if err == nil || !strings.Contains(err.Error(), "lock timeout") {
			t.Fatalf("run with a long read = %v, want a lock timeout", err)
		}
	}
	close(stop)
	group.Wait()

	// 100 ms for each of the two partitions, and the lock_timeout for the
	// inserts. The margins are for a loaded machine.
	for _, took := range runs {
		if took > 3*time.Second {
			t.Errorf("a run took %s", took)
		}
	}
	if slowest > 2*time.Second {
		t.Errorf("the slowest of %d inserts took %s", inserted, slowest)
	}
	t.Logf("%d inserts, the slowest %s; runs %v", inserted, slowest, runs)
	e.wantPartitions(t, 0, 7, partitionOf(-40), partitionOf(-39))

	if err := reader.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.mustRun(t)
	e.wantPartitions(t, 0, 7)
}

// With many partitions expired and access_events in use, a run gives up once,
// not once for each.
func TestGivesUpOnceWhileTheTableIsInUse(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "UTC")
	e.mustRun(t)
	for offset := -50; offset < -30; offset++ {
		e.addPartition(t, offset)
	}
	exec(t, e.pool, "CREATE TABLE access_events_old PARTITION OF access_events FOR VALUES FROM ('2019-01-01 00:00Z') TO ('2019-01-02 00:00Z')")
	reader, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Rollback(context.Background()) }()
	if _, err := reader.Exec(t.Context(), "SELECT count(*) FROM access_events"); err != nil {
		t.Fatal(err)
	}

	err = e.run(t.Context())

	if !errors.Is(err, store.ErrEventsLocked) {
		t.Fatalf("run = %v, want ErrEventsLocked", err)
	}
	if n := strings.Count(err.Error(), "remove the partition"); n != 1 {
		t.Errorf("%d attempts to remove, want 1: %v", n, err)
	}
	// What is left alone is still reported.
	if !strings.Contains(e.log.String(), "access_events_old") {
		t.Errorf("no line about the partition left alone:\n%s", e.log.String())
	}
	if err := reader.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.mustRun(t)
	e.wantPartitions(t, 0, 7, "access_events_old")
}

// A lock on one partition alone does not keep the others from being removed.
func TestOneLockedPartitionDoesNotStopTheRest(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "UTC")
	e.mustRun(t)
	e.addPartition(t, -40)
	e.addPartition(t, -39)
	reader, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Rollback(context.Background()) }()
	// Reads the partition without going through access_events.
	if _, err := reader.Exec(t.Context(), "SELECT count(*) FROM "+partitionOf(-40)); err != nil {
		t.Fatal(err)
	}

	err = e.run(t.Context())

	if err == nil || errors.Is(err, store.ErrEventsLocked) {
		t.Errorf("run = %v, want a failure of one partition", err)
	}
	e.wantPartitions(t, 0, 7, partitionOf(-40))
}

// The line about what was left alone names a few and counts them all.
func TestBoundsTheNamesLeftAlone(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "UTC")
	for n := range namesReported + 2 {
		exec(t, e.pool, fmt.Sprintf("CREATE TABLE access_events_x%02d PARTITION OF access_events "+
			"FOR VALUES FROM ('2019-01-%02d 00:00Z') TO ('2019-01-%02d 00:00Z')", n, n+1, n+2))
	}

	e.mustRun(t)

	log := e.log.String()
	if !strings.Contains(log, "access_events_x09]") || strings.Contains(log, "access_events_x10") ||
		!strings.Contains(log, "count=12") {
		t.Errorf("want 10 names and a count of 12:\n%s", log)
	}
}

// The removal waits for a lock for dropLockTimeout only.
func TestRemovalGivesUpOnALock(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "UTC")
	e.mustRun(t)
	e.addPartition(t, -40)
	reader, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Rollback(context.Background()) }()
	if _, err := reader.Exec(t.Context(), "SELECT count(*) FROM access_events"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- e.run(context.Background()) }()

	select {
	case err := <-done:
		if err == nil {
			t.Error("the removal succeeded under a read")
		}
	case <-time.After(5 * time.Second):
		t.Error("the removal waits for the read")
		_ = reader.Rollback(context.Background())
		t.Log("after the read:", <-done)
	}
}

// Inserts go on while partitions are created and removed, and every one that is
// stored is counted.
func TestInsertsDuringCreationAndRemoval(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "UTC")
	e.mustRun(t)
	for offset := 8; offset < 25; offset++ {
		e.addPartition(t, offset)
	}
	writers := newPool(t, e.dsn, "UTC")
	stop := make(chan struct{})
	var stored atomic.Int64
	var group sync.WaitGroup
	for writer := range 3 {
		group.Go(func() {
			events := store.New(writers)
			for n := writer; ; n += 3 {
				select {
				case <-stop:
					return
				default:
				}
				// Today of the last round and the days around it.
				at := dayOf(n % 25).Add(time.Duration(n) * time.Microsecond)
				result, err := events.Insert(t.Context(), []store.Event{event(n, at)})
				// A partition removed between the look and the insert.
				if err != nil && !strings.Contains(err.Error(), "no partition of relation") {
					t.Errorf("Insert: %v", err)
					return
				}
				stored.Add(int64(result.Inserted))
			}
		})
	}
	for round := range 20 {
		e.set(noon.AddDate(0, 0, 31+round))
		// A lock held by an insert may be too long for this attempt.
		if err := e.run(t.Context()); err != nil && !strings.Contains(err.Error(), "lock timeout") {
			t.Fatalf("run: %v", err)
		}
	}
	close(stop)
	group.Wait()
	e.mustRun(t)

	if got := query[int64](t, e.pool, "SELECT coalesce(sum(total), 0)::bigint FROM link_totals"); got != stored.Load() {
		t.Errorf("totals add up to %d, want the %d events stored", got, stored.Load())
	}
	// The days up to 19 have expired, and 31 to 57 were created by the runs.
	want := []string{partitionOf(20), partitionOf(21), partitionOf(22), partitionOf(23), partitionOf(24)}
	e.wantPartitions(t, 31, 57, want...)
}
