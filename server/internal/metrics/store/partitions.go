package store

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store/internal/db"
)

// daysAhead is how many days after today have their partition created.
const daysAhead = 7

// partitionLock is the advisory lock of whoever creates or removes partitions.
const partitionLock = "metrics.access_events.partitions"

// day is the start of the UTC day of t.
func day(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// partitionName is the table of the events of a day, such as
// access_events_20261224.
func partitionName(day time.Time) string {
	return "access_events_" + day.Format("20060102")
}

// partitions returns the names of the partitions that exist.
func (s *Store) partitions(ctx context.Context, queries *db.Queries) (map[string]bool, error) {
	names, err := queries.ListPartitions(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the partitions: %w", err)
	}
	existing := make(map[string]bool, len(names))
	for _, name := range names {
		existing[name] = true
	}
	return existing, nil
}

// CreatePartitions creates the partitions that are missing from today to
// daysAhead days after it, in UTC, and returns how many it created. It is safe
// to repeat and to run on several instances: an advisory lock lets one work at a
// time. It does not block the inserts.
func (s *Store) CreatePartitions(ctx context.Context) (created int, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("create partitions: %w", err)
	}
	// Does nothing after the commit. The lock ends with the transaction.
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", partitionLock); err != nil {
		return 0, fmt.Errorf("lock the partitions: %w", err)
	}
	// Read after the lock, to see what the previous holder created.
	existing, err := s.partitions(ctx, s.queries.WithTx(tx))
	if err != nil {
		return 0, err
	}
	today := day(s.now())
	for i := range daysAhead + 1 {
		from := today.AddDate(0, 0, i)
		if existing[partitionName(from)] {
			continue
		}
		if err := createPartition(ctx, tx, from); err != nil {
			return 0, fmt.Errorf("create the partition %s: %w", partitionName(from), err)
		}
		created++
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("create partitions: %w", err)
	}
	return created, nil
}

// createPartition makes the table apart and then attaches it. CREATE TABLE ...
// PARTITION OF would take an ACCESS EXCLUSIVE lock on access_events, which
// stops inserts and reads, and makes them queue while it waits for its turn.
// ATTACH PARTITION takes SHARE UPDATE EXCLUSIVE, which lets them through. It
// also creates the indexes of the parent on the new table.
func createPartition(ctx context.Context, tx pgx.Tx, from time.Time) error {
	name := pgx.Identifier{partitionName(from)}.Sanitize()
	// DDL takes no parameters. The values come from the clock alone, and carry
	// their offset, so the time zone of the session does not move them.
	const bound = "2006-01-02 15:04:05Z07:00"
	for _, statement := range []string{
		fmt.Sprintf("CREATE TABLE %s (LIKE access_events INCLUDING DEFAULTS INCLUDING CONSTRAINTS)", name),
		fmt.Sprintf("ALTER TABLE access_events ATTACH PARTITION %s FOR VALUES FROM ('%s') TO ('%s')",
			name, from.Format(bound), from.AddDate(0, 0, 1).Format(bound)),
	} {
		if _, err := tx.Exec(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// The pace of the retries at startup. The log gets the first failure and then
// at most one line every reportEvery.
const (
	firstRetry  = time.Second
	lastRetry   = 30 * time.Second
	reportEvery = 5 * time.Minute
)

// CreatePartitionsInBackground runs CreatePartitions until it succeeds once,
// without holding the startup back while the database is down. stop ends it and
// returns when it is over, so that the pool can be closed after.
func (s *Store) CreatePartitionsInBackground(ctx context.Context, logger *slog.Logger) (stop func()) {
	// Only stop ends it: the order of a shutdown is the caller's.
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.createUntilDone(ctx, logger, firstRetry, lastRetry)
	}()
	return func() {
		cancel()
		<-done
	}
}

func (s *Store) createUntilDone(ctx context.Context, logger *slog.Logger, wait, longest time.Duration) {
	var reported time.Time
	for failures := 0; ; {
		created, err := s.CreatePartitions(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			logger.Info("event partitions ready", "created", created, "failed_attempts", failures)
			return
		}
		failures++
		if time.Since(reported) >= reportEvery {
			reported = time.Now()
			logger.Warn("event partitions not created, retrying", "error", err, "failed_attempts", failures)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, longest)
	}
}
