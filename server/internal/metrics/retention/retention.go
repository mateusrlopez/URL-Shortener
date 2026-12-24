// Package retention keeps the partitions of the events: it creates the ones of
// the coming days and removes the ones whose events have all expired. The
// totals of the links are not touched. See docs/architecture.md and ADR 0005.
package retention

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
)

// keep is how long an event is kept, at least.
const keep = 30 * 24 * time.Hour

// The pace of the retries, and of the log. A run that fails, or finds another
// instance working, is tried again after a wait that doubles. The log gets a
// failure, and the partitions left alone, at most once every reportEvery.
const (
	firstRetry  = time.Second
	lastRetry   = 30 * time.Second
	reportEvery = 5 * time.Minute
	// namesReported bounds the line about the partitions left alone.
	namesReported = 10
)

// expired reports whether every event of the UTC day that starts at day is over
// 30 days old at now: the end of the day plus 30 days is not after now.
func expired(day, now time.Time) bool {
	return !day.AddDate(0, 0, 1).Add(keep).After(now)
}

type routine struct {
	events   *store.Store
	interval time.Duration
	logger   *slog.Logger
	// now is the clock. Tests replace it.
	now func() time.Time

	failureReported   time.Time
	leftAloneReported time.Time
}

// Start runs the routine now and then every interval, and also as each UTC day
// ends, which is when a partition expires. It does not wait for the database,
// which may be down. stop ends the routine, also in the middle of a run, and
// returns when it is over, so that the pool can be closed after.
func Start(ctx context.Context, events *store.Store, interval time.Duration, logger *slog.Logger) (stop func()) {
	r := &routine{events: events, interval: interval, logger: logger, now: time.Now}
	return start(ctx, func(ctx context.Context) { r.loop(ctx, r.run) })
}

func start(ctx context.Context, work func(context.Context)) (stop func()) {
	// Only stop ends it: the order of a shutdown is the caller's.
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		work(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

// loop calls run until ctx is done.
func (r *routine) loop(ctx context.Context, run func(context.Context) error) {
	wait, failures, ready := firstRetry, 0, false
	for {
		err := run(ctx)
		if ctx.Err() != nil {
			return
		}
		var pause time.Duration
		if err == nil {
			if !ready || failures > 0 {
				r.logger.Info("event partitions ready", "failed_attempts", failures)
			}
			wait, failures, ready = firstRetry, 0, true
			pause = r.untilNext()
		} else {
			// Another instance at work is no failure. It is still tried again
			// soon, in case that instance does not finish.
			if !errors.Is(err, store.ErrPartitionsBusy) {
				failures++
				if time.Since(r.failureReported) >= reportEvery {
					r.failureReported = time.Now()
					r.logger.Warn("event partitions not up to date, retrying", "error", err, "failed_attempts", failures)
				}
			}
			pause = min(wait, r.untilNext())
			wait = min(2*wait, lastRetry)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// untilNext is how long until the next run: the interval, or less if the UTC
// day ends before. With the interval alone, an event could be kept for up to an
// interval more than 31 days.
func (r *routine) untilNext() time.Duration {
	now := r.now().UTC()
	midnight := now.Truncate(24 * time.Hour).Add(24 * time.Hour)
	return min(r.interval, midnight.Sub(now))
}

// run creates the missing partitions and removes the expired ones, holding the
// lock. A partition that fails does not stop the others: the error joins every
// failure.
func (r *routine) run(ctx context.Context) error {
	lock, err := r.events.LockPartitions(ctx)
	if err != nil {
		return err
	}
	defer lock.Release(ctx)

	now := r.now()
	created, createErr := lock.CreatePartitions(ctx, now)
	if len(created) > 0 {
		r.logger.Info("event partitions created", "days", dates(created))
	}
	partitions, err := lock.Partitions(ctx)
	if err != nil {
		return errors.Join(createErr, err)
	}

	failures := []error{createErr}
	var removed []time.Time
	var leftAlone []string
	for _, partition := range partitions {
		switch {
		case partition.Day.IsZero():
			leftAlone = append(leftAlone, partition.Name)
		case expired(partition.Day, now):
			if err := lock.DropPartition(ctx, partition); err != nil {
				failures = append(failures, err)
				continue
			}
			removed = append(removed, partition.Day)
		}
	}
	if len(removed) > 0 {
		r.logger.Info("event partitions removed", "days", dates(removed))
	}
	if len(leftAlone) > 0 && time.Since(r.leftAloneReported) >= reportEvery {
		r.leftAloneReported = time.Now()
		r.logger.Warn("partitions of access_events left alone: not the name and range of a day",
			"partitions", leftAlone[:min(len(leftAlone), namesReported)], "count", len(leftAlone))
	}
	return errors.Join(failures...)
}

func dates(days []time.Time) []string {
	dates := make([]string, len(days))
	for i, day := range days {
		dates[i] = day.Format(time.DateOnly)
	}
	return dates
}
