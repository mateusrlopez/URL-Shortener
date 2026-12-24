package retention

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// runs drives the loop for a while in a synctest bubble, whose clock starts at
// midnight UTC, and returns when each run happened and the log.
func runs(t *testing.T, interval, wait, during time.Duration, result func(n int) error) ([]time.Duration, string) {
	t.Helper()
	var at []time.Duration
	var log syncBuffer
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(wait)
		began := time.Now()
		r := &routine{interval: interval, now: time.Now, logger: slog.New(slog.NewTextHandler(&log, nil))}
		stop := start(t.Context(), func(ctx context.Context) {
			r.loop(ctx, func(context.Context) error {
				at = append(at, time.Since(began))
				return result(len(at))
			})
		})
		time.Sleep(during)
		synctest.Wait()
		stop()
	})
	return at, log.String()
}

// AC-EVT-09: the routine runs at startup and then every interval.
func TestRunsAtStartupAndEveryInterval(t *testing.T) {
	at, log := runs(t, time.Hour, 0, 3*time.Hour+time.Minute, func(int) error { return nil })

	if want := []time.Duration{0, time.Hour, 2 * time.Hour, 3 * time.Hour}; !slices.Equal(at, want) {
		t.Errorf("runs at %v, want %v", at, want)
	}
	if n := strings.Count(log, "event partitions ready"); n != 1 {
		t.Errorf("%d lines about being ready, want 1:\n%s", n, log)
	}
}

// AC-EVT-09: it also runs as the UTC day ends, when a partition expires.
func TestRunsAsTheDayEnds(t *testing.T) {
	at, _ := runs(t, time.Hour, 23*time.Hour+30*time.Minute, 2*time.Hour, func(int) error { return nil })

	if want := []time.Duration{0, 30 * time.Minute, 90 * time.Minute}; !slices.Equal(at, want) {
		t.Errorf("runs at %v, want %v", at, want)
	}
}

// A failure is tried again sooner than the next interval, with a wait that
// doubles up to 30 s, and the log gets one line every 5 minutes.
func TestRetriesWithAGrowingWait(t *testing.T) {
	at, log := runs(t, time.Hour, 0, 12*time.Minute, func(int) error { return errors.New("down") })

	var waits []time.Duration
	for i := 1; i < 8; i++ {
		waits = append(waits, at[i]-at[i-1])
	}
	s := time.Second
	if want := []time.Duration{s, 2 * s, 4 * s, 8 * s, 16 * s, 30 * s, 30 * s}; !slices.Equal(waits, want) {
		t.Errorf("waits %v, want %v", waits, want)
	}
	if n := strings.Count(log, "retrying"); n != 3 {
		t.Errorf("%d lines in 12 minutes of failures, want 3:\n%s", n, log)
	}
}

// After a success, the next run is an interval away and a new failure starts
// from the shortest wait.
func TestRecovers(t *testing.T) {
	at, log := runs(t, time.Hour, 0, time.Hour+8*time.Second, func(n int) error {
		if n == 3 {
			return nil
		}
		return errors.New("down")
	})

	s := time.Second
	want := []time.Duration{0, s, 3 * s, time.Hour + 3*s, time.Hour + 4*s, time.Hour + 6*s}
	if !slices.Equal(at, want) {
		t.Errorf("runs at %v, want %v", at, want)
	}
	if !strings.Contains(log, `msg="event partitions ready" failed_attempts=2`) {
		t.Errorf("no line about the recovery:\n%s", log)
	}
}

// Another instance at work is tried again soon, and is not reported.
func TestBusyIsNotAFailure(t *testing.T) {
	at, log := runs(t, time.Hour, 0, 2*time.Second, func(n int) error {
		if n == 1 {
			return store.ErrPartitionsBusy
		}
		return nil
	})

	if want := []time.Duration{0, time.Second}; !slices.Equal(at, want) {
		t.Errorf("runs at %v, want %v", at, want)
	}
	if strings.Contains(log, "retrying") || !strings.Contains(log, "failed_attempts=0") {
		t.Errorf("log:\n%s", log)
	}
}

// AC-EVT-09: a run that began before midnight is followed by another at once,
// which removes what expired meanwhile. After it, the interval holds again.
func TestRunsAgainAfterARunAcrossMidnight(t *testing.T) {
	const took = 50 * time.Millisecond
	for name, first := range map[string]error{"completed": nil, "failed": errors.New("down")} {
		t.Run(name, func(t *testing.T) {
			at, _ := runs(t, time.Hour, 24*time.Hour-10*time.Millisecond, time.Hour+time.Second, func(n int) error {
				if n == 1 {
					time.Sleep(took)
					return first
				}
				return nil
			})

			if want := []time.Duration{0, took, took + time.Hour}; !slices.Equal(at, want) {
				t.Errorf("runs at %v, want %v", at, want)
			}
		})
	}
}

// A retry does not wait past midnight.
func TestRetriesAsTheDayEnds(t *testing.T) {
	at, _ := runs(t, time.Hour, 24*time.Hour-10*time.Second, 30*time.Second, func(int) error {
		return errors.New("down")
	})

	s := time.Second
	if want := []time.Duration{0, s, 3 * s, 7 * s, 10 * s, 26 * s}; !slices.Equal(at, want) {
		t.Errorf("runs at %v, want %v", at, want)
	}
}

// A lock that stays busy, with no run completing, is reported once after 5
// minutes and then every 5 minutes.
func TestReportsALockThatStaysBusy(t *testing.T) {
	busy := func(int) error { return store.ErrPartitionsBusy }
	for during, want := range map[time.Duration]int{
		4 * time.Minute:  0,
		6 * time.Minute:  1,
		12 * time.Minute: 2,
	} {
		_, log := runs(t, time.Hour, 0, during, busy)
		if n := strings.Count(log, "retrying"); n != want {
			t.Errorf("%d lines in %s of a busy lock, want %d:\n%s", n, during, want, log)
		}
	}
}

// A skip now and then stays silent, however long the instance has run: the 5
// minutes start over with each completed run.
func TestASkipIsSilent(t *testing.T) {
	_, log := runs(t, time.Hour, 0, 5*time.Hour, func(n int) error {
		if n%2 == 1 {
			return store.ErrPartitionsBusy
		}
		return nil
	})

	if strings.Contains(log, "retrying") {
		t.Errorf("log:\n%s", log)
	}
}

// stop returns promptly from the wait between two runs.
func TestStopWhileWaiting(t *testing.T) {
	for _, result := range []error{nil, errors.New("down")} {
		synctest.Test(t, func(t *testing.T) {
			r := &routine{interval: time.Hour, now: time.Now, logger: slog.New(slog.DiscardHandler)}
			stop := start(t.Context(), func(ctx context.Context) {
				r.loop(ctx, func(context.Context) error { return result })
			})
			synctest.Wait()
			began := time.Now()
			stop()
			if took := time.Since(began); took != 0 {
				t.Errorf("stop took %s", took)
			}
		})
	}
}

// stop returns only when the work in the background is over, so that the caller
// may close the pool. Only stop ends it.
func TestStopWaitsForTheWorkToEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		look, release := make(chan struct{}), make(chan struct{})
		var seen error
		stop := start(ctx, func(ctx context.Context) {
			<-look
			seen = ctx.Err()
			<-ctx.Done()
			<-release
		})
		cancel()
		look <- struct{}{}
		synctest.Wait()
		if seen != nil {
			t.Errorf("the work saw the context of the caller end: %v", seen)
		}
		stopped := false
		go func() {
			stop()
			stopped = true
		}()
		synctest.Wait()
		if stopped {
			t.Error("stop returned while the work was running")
		}
		close(release)
		synctest.Wait()
		if !stopped {
			t.Error("stop did not return")
		}
	})
}

// stopWithin fails the test unless stop returns quickly.
func stopWithin(t *testing.T, stop func()) {
	t.Helper()
	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not return")
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// A shutdown ends a run that waits for a lock on the table, and leaves the
// lock of the partitions to the other instances.
func TestStopDuringARun(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "UTC")
	holder, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(context.Background()) }()
	if _, err := holder.Exec(t.Context(), "LOCK TABLE access_events IN SHARE UPDATE EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	stop := Start(t.Context(), e.events, time.Hour, slog.New(slog.DiscardHandler))
	waitFor(t, "the run to wait", func() bool {
		return query[int](t, e.pool, `SELECT count(*) FROM pg_locks WHERE NOT granted
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`) > 0
	})

	stopWithin(t, stop)

	// The pool destroys the connection of the canceled statement in the
	// background: only the one of the test stays.
	waitFor(t, "the connection", func() bool { return e.pool.Stat().AcquiredConns() == 1 })
	if err := holder.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the lock of the partitions", func() bool {
		lock, err := e.events.LockPartitions(t.Context())
		if err != nil {
			return false
		}
		lock.Release(t.Context())
		return true
	})
}

// A shutdown ends a run that the database never answers.
func TestStopWithASilentDatabase(t *testing.T) {
	t.Parallel()
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := silent.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	pool := newPool(t, "postgres://user@"+silent.Addr().String()+"/name?sslmode=disable&connect_timeout=2", "UTC")
	stop := Start(t.Context(), store.New(pool), time.Hour, slog.New(slog.DiscardHandler))
	select {
	case conn := <-accepted:
		defer func() { _ = conn.Close() }()
	case <-time.After(time.Minute):
		t.Fatal("no connection")
	}

	stopWithin(t, stop)
}

// The startup does not fail with the database down: the routine retries, writes
// one line, and creates the partitions once the database is back.
func TestRetriesUntilTheDatabaseReturns(t *testing.T) {
	t.Parallel()
	db := testkit.DedicatedPostgres(t)
	db.Stop(t)
	var log syncBuffer
	stop := Start(t.Context(), store.New(db.Pool), time.Hour, slog.New(slog.NewTextHandler(&log, nil)))
	defer stopWithin(t, stop)
	waitFor(t, "a failure", func() bool { return strings.Contains(log.String(), "retrying") })

	db.Start(t)

	waitFor(t, "the partitions", func() bool { return strings.Contains(log.String(), "event partitions ready") })
	if n := strings.Count(log.String(), "retrying"); n != 1 {
		t.Errorf("%d lines about failures, want 1:\n%s", n, log.String())
	}
	var n int
	err := db.Pool.QueryRow(t.Context(),
		"SELECT count(*) FROM pg_inherits WHERE inhparent = 'access_events'::regclass").Scan(&n)
	if err != nil || n != 8 {
		t.Errorf("%d partitions, %v; want 8", n, err)
	}
}
