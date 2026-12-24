package consume

import (
	"errors"
	"runtime/debug"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	goredis "github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/stream"
)

// entry is one event and the id of its message.
type entry struct {
	id    string
	event store.Event
}

// batch is what is left to do with the messages of one delivery.
type batch struct {
	malformed []string
	// groups are the events still to store, each inserted at once. All events
	// of a group are of one day, so that a group that has no partition is
	// dropped whole and its messages are known.
	groups [][]entry
}

func newBatch(messages []goredis.XMessage) *batch {
	b := &batch{}
	days := map[int64]int{}
	for _, message := range messages {
		event, err := stream.Decode(message.Values)
		if err != nil {
			b.malformed = append(b.malformed, message.ID)
			continue
		}
		day := event.At.Truncate(24 * time.Hour).Unix()
		i, ok := days[day]
		if !ok {
			i = len(b.groups)
			days[day] = i
			b.groups = append(b.groups, nil)
		}
		b.groups[i] = append(b.groups[i], entry{message.ID, event})
	}
	return b
}

// handle stores the messages delivered at deliveredAt. While the database is
// not available it tries again, and once ClaimAfter passed it leaves them
// pending, for a later delivery, so that they do not hold back the others.
func (c *Consumer) handle(messages []goredis.XMessage, deliveredAt time.Time) {
	if len(messages) == 0 {
		return
	}
	b := newBatch(messages)
	c.dropMalformed(b.malformed)
	for wait := firstRetry; ; wait = min(2*wait, lastRetry) {
		err := c.store(b)
		if err == nil || c.work.Err() != nil {
			return
		}
		c.failures.log(c.work, c.logger, "events not stored, retrying", cause(err))
		if time.Since(deliveredAt) >= c.cfg.ClaimAfter || !c.sleep(wait) {
			return
		}
	}
}

func (c *Consumer) dropMalformed(ids []string) {
	if len(ids) == 0 {
		return
	}
	dropped, err := c.ack(ids)
	if err != nil {
		c.failures.log(c.work, c.logger, "events not acknowledged", cause(err))
		return
	}
	if dropped > 0 {
		c.metrics.EventsDroppedConsumerMalformed(dropped)
		c.failures.log(c.work, c.logger, "events dropped by the consumer", "malformed message")
	}
}

// store inserts what is left of the batch. It returns an error when the
// database is not available, and keeps in the batch what was not stored. A
// group that gets any other error, which may be of that group alone, is left
// pending for a later delivery, and the other groups are stored.
//
// A group that the database refuses is split in halves until the messages at
// fault are alone, so that they do not take the others with them.
func (c *Consumer) store(b *batch) error {
	for len(b.groups) > 0 {
		if c.work.Err() != nil {
			return c.work.Err()
		}
		entries := b.groups[len(b.groups)-1]
		result, err := c.insert(entries)
		switch {
		case err == nil:
			c.stored(entries, result)
		case !refused(err) && !answered(err):
			return err
		case !refused(err):
			c.failures.log(c.work, c.logger, "events not stored, left pending", cause(err))
		case len(entries) > 1:
			half := len(entries) / 2
			b.groups[len(b.groups)-1] = entries[half:]
			b.groups = append(b.groups, entries[:half])
			continue
		default:
			c.failed(entries[0].id, err)
		}
		b.groups = b.groups[:len(b.groups)-1]
	}
	return nil
}

var errPanic = errors.New("the storage of an event panicked")

func (c *Consumer) insert(entries []entry) (result store.Result, err error) {
	// A message that crashes the storage must not crash the instance with it.
	defer func() {
		if recover() != nil {
			err = errPanic
			// Not the value, which may hold what the event had.
			c.failures.log(c.work, c.logger, "the storage of events panicked", cause(err),
				"stack", string(debug.Stack()))
		}
	}()
	events := make([]store.Event, len(entries))
	for i := range entries {
		events[i] = entries[i].event
	}
	return c.events.Insert(c.work, events)
}

// stored acknowledges and counts a group that was inserted.
func (c *Consumer) stored(entries []entry, result store.Result) {
	c.metrics.EventsStored(result.Inserted)
	c.metrics.EventsDuplicate(result.Duplicates)
	c.beforeAck()
	if c.work.Err() != nil {
		return
	}
	ids := make([]string, len(entries))
	for i := range entries {
		ids[i] = entries[i].id
	}
	removed, err := c.ack(ids)
	if err != nil {
		// Delivered again, and counted once.
		c.failures.log(c.work, c.logger, "events not acknowledged", cause(err))
		return
	}
	if result.NoPartition > 0 && removed > 0 {
		c.metrics.EventsDroppedConsumerNoPartition(min(removed, result.NoPartition))
		c.failures.log(c.work, c.logger, "events dropped by the consumer", "no partition for their day")
	}
}

// failed counts a delivery that the database refused.
func (c *Consumer) failed(id string, cameOf error) {
	c.failures.log(c.work, c.logger, "event refused by the database", cause(cameOf))
	dropped, err := c.fail(id)
	if err != nil {
		c.failures.log(c.work, c.logger, "failed delivery not counted", cause(err))
		return
	}
	if dropped > 0 {
		c.metrics.EventsDroppedConsumerFailed(dropped)
		c.failures.log(c.work, c.logger, "events dropped by the consumer", "failed too many deliveries")
	}
}

// refused reports whether err is the database saying that the data of the batch
// cannot be stored. Only these errors count toward the drop of a message.
// Anything else, such as a lost connection, a time limit, a pool with no free
// connection, a shutdown, a missing partition or an error not listed here,
// never drops a message.
func refused(err error) bool {
	if errors.Is(err, errPanic) {
		return true
	}
	var reply *pgconn.PgError
	if !errors.As(err, &reply) || len(reply.Code) != 5 {
		return false
	}
	// Cardinality violation, data exception, integrity constraint violation and
	// program limit exceeded.
	return slices.Contains([]string{"21", "22", "23", "54"}, reply.Code[:2])
}

// answered reports whether err came from a database that is there to answer:
// an error of PostgreSQL other than those of a connection, of its resources,
// of an operator, such as a time limit or a shutdown, or of its system.
func answered(err error) bool {
	var connect *pgconn.ConnectError
	var reply *pgconn.PgError
	if errors.As(err, &connect) || !errors.As(err, &reply) || len(reply.Code) != 5 {
		return false
	}
	return !slices.Contains([]string{"08", "53", "57", "58"}, reply.Code[:2])
}
