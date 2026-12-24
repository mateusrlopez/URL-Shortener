package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store/internal/db"
)

// daysAhead is how many days after today have their partition created.
const daysAhead = 7

// partitionLock is the advisory lock of whoever creates or removes partitions.
const partitionLock = "metrics.access_events.partitions"

// dropLockTimeout is how long the removal of a partition waits for a lock. It
// needs an ACCESS EXCLUSIVE lock on access_events, and while it waits for one,
// behind a long read for instance, every insert queues behind it.
const dropLockTimeout = "100ms"

// lockNotAvailable is the error code of PostgreSQL for a lock that was not had
// within lock_timeout.
const lockNotAvailable = "55P03"

// day is the start of the UTC day of t.
func day(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// partitionPrefix and partitionDay make the name of a partition.
const (
	partitionPrefix = "access_events_"
	partitionDay    = "20060102"
)

// partitionName is the table of the events of a day, such as
// access_events_20261224.
func partitionName(day time.Time) string {
	return partitionPrefix + day.Format(partitionDay)
}

// partitionBounds is the range of the partition of a day, as PostgreSQL writes
// it in UTC and in the ISO date style.
func partitionBounds(day time.Time) string {
	const bound = "2006-01-02 15:04:05-07"
	return fmt.Sprintf("FOR VALUES FROM ('%s') TO ('%s')",
		day.Format(bound), day.AddDate(0, 0, 1).Format(bound))
}

// partitionNames returns the names of the partitions that exist.
func partitionNames(ctx context.Context, queries *db.Queries) (map[string]bool, error) {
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

// ErrPartitionsBusy means that another holder has the lock of the partitions.
var ErrPartitionsBusy = errors.New("another instance is working on the partitions")

// PartitionLock is the advisory lock of the partitions, held on a connection of
// its own. Whatever creates or removes partitions runs on that connection, so
// that nothing goes on once the lock is lost.
type PartitionLock struct {
	conn *pgxpool.Conn
}

// LockPartitions takes the lock, so that one instance at a time works on the
// partitions. It does not wait for it: when another holds it, LockPartitions
// returns ErrPartitionsBusy and gives the connection back at once. The caller
// releases the lock.
func (s *Store) LockPartitions(ctx context.Context) (*PartitionLock, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("lock the partitions: %w", err)
	}
	lock := &PartitionLock{conn: conn}
	var locked bool
	err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1, 0))", partitionLock).Scan(&locked)
	if err != nil {
		// The answer may be lost after the lock was taken.
		lock.discard(ctx)
		return nil, fmt.Errorf("lock the partitions: %w", err)
	}
	if !locked {
		conn.Release()
		return nil, ErrPartitionsBusy
	}
	return lock, nil
}

// Release gives the lock and the connection back. When the lock cannot be given
// back, such as when ctx is done, it closes the connection, which ends the lock
// with the session.
func (l *PartitionLock) Release(ctx context.Context) {
	if ctx.Err() == nil {
		var unlocked bool
		err := l.conn.QueryRow(ctx, "SELECT pg_advisory_unlock(hashtextextended($1, 0))", partitionLock).Scan(&unlocked)
		if err == nil && unlocked {
			l.conn.Release()
			return
		}
	}
	l.discard(ctx)
}

func (l *PartitionLock) discard(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_ = l.conn.Conn().Close(ctx)
	// The pool destroys a closed connection.
	l.conn.Release()
}

// CreatePartitions creates the partitions that are missing from the UTC day of
// now to daysAhead days after it, and returns their days. Each one has its own
// transaction, so that one that fails does not stop the others: the error joins
// every failure. It does not block the inserts.
func (l *PartitionLock) CreatePartitions(ctx context.Context, now time.Time) (created []time.Time, err error) {
	// Read after the lock, to see what the previous holder created.
	existing, err := partitionNames(ctx, db.New(l.conn))
	if err != nil {
		return nil, err
	}
	today := day(now)
	var failures []error
	for i := range daysAhead + 1 {
		from := today.AddDate(0, 0, i)
		if existing[partitionName(from)] {
			continue
		}
		err := pgx.BeginFunc(ctx, l.conn, func(tx pgx.Tx) error { return createPartition(ctx, tx, from) })
		if err != nil {
			failures = append(failures, fmt.Errorf("create the partition %s: %w", partitionName(from), err))
			continue
		}
		created = append(created, from)
	}
	return created, errors.Join(failures...)
}

// Partition is a partition of access_events.
type Partition struct {
	Name string
	// Day is the UTC day whose events it holds. It is zero unless the partition
	// is one that this package makes: the table of a day, with the name and the
	// range of that day.
	Day    time.Time
	schema string
}

// Partitions returns the partitions of access_events, from the catalog.
func (l *PartitionLock) Partitions(ctx context.Context) ([]Partition, error) {
	var partitions []Partition
	err := pgx.BeginFunc(ctx, l.conn, func(tx pgx.Tx) error {
		if err := writeRangesInUTC(ctx, tx); err != nil {
			return err
		}
		rows, err := db.New(tx).DescribePartitions(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			partitions = append(partitions, Partition{
				Name: row.Name, schema: row.Schema, Day: dayOfPartition(row.Name, row.Attached, row.Bounds),
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list the partitions: %w", err)
	}
	return partitions, nil
}

// writeRangesInUTC makes the catalog write the ranges as partitionBounds does,
// until the transaction ends: they follow the time zone and the date style of
// the session.
func writeRangesInUTC(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT set_config('TimeZone', 'UTC', true), set_config('DateStyle', 'ISO', true)")
	return err
}

// dayOfPartition is the day of a partition that this package makes, and zero
// for any other: see Partition.Day.
func dayOfPartition(name string, attached bool, bounds string) time.Time {
	digits, _ := strings.CutPrefix(name, partitionPrefix)
	of, err := time.Parse(partitionDay, digits)
	if err != nil || !attached || partitionName(of) != name || partitionBounds(of) != bounds {
		return time.Time{}
	}
	return of
}

// ErrEventsLocked means that the lock of access_events, which every removal
// needs, was not had within dropLockTimeout.
var ErrEventsLocked = errors.New("access_events is in use")

// DropPartition removes a partition and its events, and reports whether it did.
// The totals stay. It takes only a partition with a Day, as returned by
// Partitions, and leaves alone one that stopped being that partition since.
//
// It drops the table in one step, without detaching it first, so that no table
// is ever left under the name of a partition. It gives up after dropLockTimeout
// rather than make the inserts wait, and the caller tries again later.
//
// access_events is locked first, the order of an insert, so that the two cannot
// deadlock. ErrEventsLocked means that no other partition can be removed now
// either.
func (l *PartitionLock) DropPartition(ctx context.Context, partition Partition) (removed bool, err error) {
	if partition.Day.IsZero() {
		return false, fmt.Errorf("remove the partition %s: not a partition of a day", partition.Name)
	}
	err = pgx.BeginFunc(ctx, l.conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('lock_timeout', $1, true)", dropLockTimeout); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "LOCK TABLE ONLY access_events IN ACCESS EXCLUSIVE MODE"); err != nil {
			var failed *pgconn.PgError
			if errors.As(err, &failed) && failed.Code == lockNotAvailable {
				return fmt.Errorf("%w: %w", ErrEventsLocked, err)
			}
			return err
		}
		// Read under the lock, which keeps it true until the drop.
		if err := writeRangesInUTC(ctx, tx); err != nil {
			return err
		}
		row, err := db.New(tx).DescribePartition(ctx, db.DescribePartitionParams{
			Schema: partition.schema, Name: partition.Name,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !dayOfPartition(partition.Name, row.Attached, row.Bounds).Equal(partition.Day) {
			return nil
		}
		if _, err := tx.Exec(ctx, "DROP TABLE "+pgx.Identifier{partition.schema, partition.Name}.Sanitize()); err != nil {
			return err
		}
		removed = true
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("remove the partition %s: %w", partition.Name, err)
	}
	return removed, nil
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
