// Package store writes the events and the totals of the metrics module to
// PostgreSQL. It owns the tables access_events and link_totals.
package store

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store/internal/db"
)

// precision is what an instant is cut to before it is stored: the one of
// timestamptz. The time is part of the primary key, so the deliveries of one
// event must give the same stored instant.
const precision = time.Microsecond

// Event is one visit that resulted in a redirect.
type Event struct {
	// ID and At identify the event: a redelivery carries the same two.
	ID     [16]byte
	At     time.Time
	LinkID links.ID
	// Referrer and UserAgent are the raw headers, empty when absent.
	Referrer  string
	UserAgent string
	IP        netip.Addr
}

// Result says what happened to each event of a batch: the three add up to its
// length.
type Result struct {
	// Inserted events are new, and were added to the totals.
	Inserted int
	// Duplicates were already stored, or came more than once in the batch.
	Duplicates int
	// NoPartition events are of a day that has no partition and will not get
	// one: too old, or too far ahead. They are not stored, and delivering them
	// again changes nothing, so the caller counts them as dropped.
	NoPartition int
}

// Store writes to PostgreSQL. Its errors never carry a referrer, a user agent
// or an IP.
type Store struct {
	pool    *pgxpool.Pool
	queries *db.Queries
	// now is the clock that says which days need a partition. Tests replace it.
	now func() time.Time
}

// New returns a Store that uses pool.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool, queries: db.New(pool), now: time.Now}
}

// ErrNoPartition means that a day which should have a partition, from today to
// daysAhead, has none yet. Insert stored nothing, and the fault is not in the
// batch: the same batch is stored once the partition exists. The caller tells it
// from other failures with errors.Is, delivers the batch again and does not
// count that delivery toward the limit at which messages are dropped.
var ErrNoPartition = errors.New("the partition of a current day does not exist yet")

// Insert stores a batch and adds its new events to the totals of their links,
// all or nothing. It is safe to deliver a batch again, also concurrently.
//
// Events of a day without a partition are left out and counted, see Result.
// The exception is a day from today to daysAhead: its partition is on the way,
// so Insert stores nothing and returns ErrNoPartition.
func (s *Store) Insert(ctx context.Context, events []Event) (Result, error) {
	if len(events) == 0 {
		return Result{}, nil
	}
	partitions, err := partitionNames(ctx, s.queries)
	if err != nil {
		return Result{}, err
	}
	first := day(s.now())
	last := first.AddDate(0, 0, daysAhead)

	var result Result
	n := len(events)
	params := db.InsertEventsParams{
		OccurredAts:      make([]time.Time, 0, n),
		Ids:              make([]pgtype.UUID, 0, n),
		LinkIds:          make([]pgtype.UUID, 0, n),
		Referrers:        make([]string, 0, n),
		UserAgents:       make([]string, 0, n),
		Ips:              make([]netip.Addr, 0, n),
		ReferrerDomains:  make([]string, 0, n),
		Browsers:         make([]string, 0, n),
		OperatingSystems: make([]string, 0, n),
		Devices:          make([]string, 0, n),
	}
	for _, event := range events {
		at := event.At.UTC().Truncate(precision)
		if of := day(at); !partitions[partitionName(of)] {
			if !of.Before(first) && !of.After(last) {
				return Result{}, fmt.Errorf("insert events: %w", ErrNoPartition)
			}
			result.NoPartition++
			continue
		}
		referrer, userAgent := clean(event.Referrer), clean(event.UserAgent)
		agent := parseAgent(userAgent)

		params.OccurredAts = append(params.OccurredAts, at)
		params.Ids = append(params.Ids, pgtype.UUID{Bytes: event.ID, Valid: true})
		params.LinkIds = append(params.LinkIds, pgtype.UUID{Bytes: event.LinkID, Valid: true})
		params.Referrers = append(params.Referrers, referrer)
		params.UserAgents = append(params.UserAgents, userAgent)
		// inet has no zone, and an IPv4 address mapped into IPv6 is IPv4.
		params.Ips = append(params.Ips, event.IP.WithZone("").Unmap())
		params.ReferrerDomains = append(params.ReferrerDomains, referrerDomain(referrer))
		params.Browsers = append(params.Browsers, agent.browser)
		params.OperatingSystems = append(params.OperatingSystems, agent.os)
		params.Devices = append(params.Devices, agent.device)
	}
	if len(params.Ids) == 0 {
		return result, nil
	}
	inserted, err := s.queries.InsertEvents(ctx, params)
	if err != nil {
		return Result{}, fmt.Errorf("insert events: %w", err)
	}
	result.Inserted = int(inserted)
	result.Duplicates = len(params.Ids) - result.Inserted
	return result, nil
}
