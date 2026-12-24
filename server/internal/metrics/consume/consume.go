// Package consume takes the events from the stream in redis-state and stores
// them in the database, with the consumer group that every instance shares. See
// docs/architecture.md and ADR 0004.
//
// A message is acknowledged and deleted only after the commit, so it is
// delivered at least once, and store counts it once. A message that is not
// acknowledged is delivered again, to any consumer, once ClaimAfter passed
// since its last delivery.
//
// The delivery counter of Redis also grows while the database is down, so it is
// not used. The failed deliveries that count are kept in a hash of redis-state,
// which only grows when the database answered and refused the message.
package consume

import (
	"context"
	"crypto/rand"
	"log/slog"
	"strings"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/stream"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/redis"
)

// Metrics counts what happens to the events of the stream.
type Metrics interface {
	EventsStored(n int)
	EventsDuplicate(n int)
	EventsDroppedConsumerMalformed(n int)
	EventsDroppedConsumerNoPartition(n int)
	EventsDroppedConsumerFailed(n int)
	// EventsPending takes the length of the stream.
	EventsPending(n int)
}

const (
	// group is the consumer group of all instances.
	group = "consumers"
	// failuresKey is the hash with the failed deliveries of each message.
	failuresKey = "events:failures"
	// firstID is where a scan of the pending messages starts.
	firstID = "0-0"
)

// The pace of the waits after a failure, and of the gauge of pending events.
const (
	firstRetry   = 100 * time.Millisecond
	lastRetry    = 5 * time.Second
	pendingEvery = time.Second
)

// readLimit is how long a read or a claim waits for its reply. Redis delivers
// the messages even when nobody waits for them anymore, and they would then
// stay pending for ClaimAfter, so it waits out a stall of redis-state.
const readLimit = 10 * time.Second

// Consumer reads the stream and stores its events.
type Consumer struct {
	// client is its own, so that the consumer never takes a connection that the
	// publisher waits for.
	client  *goredis.Client
	timeout time.Duration
	// reader is for the reads and claims, which wait up to readLimit. A
	// shutdown closes it, to end such a wait.
	reader  *goredis.Client
	cfg     config.Consumer
	events  *store.Store
	metrics Metrics
	logger  *slog.Logger
	// name is that of this consumer in the group, one for each process.
	name string

	// stop asks for no new batch, work is what bounds the batch in progress and
	// done is closed when both goroutines ended.
	stop, done chan struct{}
	work       context.Context
	cancelWork context.CancelFunc
	close      sync.Once

	failures report

	// beforeAck runs between a commit and its acknowledgment. Tests set it.
	beforeAck func()
}

// Start returns a Consumer that runs until Close. It does not wait for
// redis-state or the database, which may be down. Its calls keep the values of
// ctx and not its end: only Close stops it.
func Start(ctx context.Context, redisState config.Redis, cfg config.Consumer, events *store.Store,
	metrics Metrics, logger *slog.Logger,
) *Consumer {
	c := newConsumer(ctx, redisState, cfg, events, metrics, logger)
	c.start()
	return c
}

func newConsumer(ctx context.Context, redisState config.Redis, cfg config.Consumer, events *store.Store,
	metrics Metrics, logger *slog.Logger,
) *Consumer {
	// One connection for the loop and one for the gauge.
	redisState.PoolSize = 2
	reader := redisState
	reader.PoolSize, reader.Timeout = 1, readLimit
	c := &Consumer{
		client: redis.NewClient(redisState), timeout: redisState.Timeout, cfg: cfg,
		reader: redis.NewClient(reader),
		events: events, metrics: metrics, logger: logger,
		name: rand.Text(),
		stop: make(chan struct{}), done: make(chan struct{}),
		beforeAck: func() {},
	}
	work, cancel := context.WithCancel(context.WithoutCancel(ctx))
	// A canceled context does not end a read that waits for its reply.
	context.AfterFunc(work, c.closeReader)
	c.work, c.cancelWork = work, cancel
	return c
}

func (c *Consumer) start() {
	var running sync.WaitGroup
	running.Go(c.consume)
	running.Go(c.watchPending)
	go func() {
		running.Wait()
		close(c.done)
	}()
}

// Close stops reading and lets the batch in progress finish. When ctx is close
// to its end, it cancels that batch: what was not acknowledged stays pending,
// and another consumer takes it over.
func (c *Consumer) Close(ctx context.Context) {
	c.close.Do(func() {
		close(c.stop)
		// A read in progress has the time of any other call to finish.
		interrupt := time.AfterFunc(c.timeout, c.closeReader)
		defer interrupt.Stop()
		// Some of the time is left to the caller, to close the pools.
		if deadline, ok := ctx.Deadline(); ok {
			left := time.Until(deadline)
			timer := time.AfterFunc(left-min(time.Second, left/4), c.cancelWork)
			defer timer.Stop()
		}
		defer context.AfterFunc(ctx, c.cancelWork)()
		<-c.done
		c.cancelWork()
		_ = c.client.Close()
	})
}

// closeReader ends a read that waits for its reply.
func (c *Consumer) closeReader() { _ = c.reader.Close() }

func (c *Consumer) stopping() bool {
	select {
	case <-c.stop:
		return true
	default:
		return false
	}
}

// sleep waits for d, and reports false if the Consumer is stopping.
func (c *Consumer) sleep(d time.Duration) bool {
	select {
	case <-c.stop:
		return false
	case <-time.After(d):
		return true
	}
}

// readCall bounds one read or claim.
func (c *Consumer) readCall() (context.Context, context.CancelFunc) {
	return context.WithTimeout(c.work, readLimit)
}

// call bounds one other call to redis-state.
func (c *Consumer) call() (context.Context, context.CancelFunc) {
	return context.WithTimeout(c.work, c.timeout)
}

// consume is the loop: it takes over what is due, then reads what is new.
func (c *Consumer) consume() {
	var (
		nextClaim, nextSweep time.Time
		cursor               = firstID
		// The group is created when redis-state says that there is none, and
		// not before: past its memory limit it refuses that command even for a
		// group that exists, and its stream still has to be drained.
		ready = true
		wait  = firstRetry
	)
	// failed reports a failure of redis-state and waits before the next call.
	failed := func(msg string, err error) {
		// The stream or the group vanished, with a redis-state that was emptied.
		if strings.HasPrefix(err.Error(), "NOGROUP") {
			ready, cursor = false, firstID
		} else if !c.stopping() {
			c.failures.log(c.work, c.logger, msg, cause(err))
		}
		c.sleep(wait)
		wait = min(2*wait, lastRetry)
	}
	// A look at the abandoned messages often enough that they wait little more
	// than ClaimAfter.
	claimEvery := max(c.cfg.ClaimAfter/10, 10*time.Millisecond)

	for !c.stopping() {
		if !ready {
			if err := c.createGroup(); err != nil {
				failed("events not consumed: no consumer group", err)
				continue
			}
			ready = true
		}
		began := time.Now()
		if !began.Before(nextClaim) {
			messages, next, err := c.claim(cursor)
			if err != nil {
				failed("pending events not taken over", err)
				continue
			}
			// A scan goes on, one batch for each turn, until it is back at the start.
			if cursor = next; cursor == firstID {
				nextClaim = began.Add(claimEvery)
			}
			c.handle(messages, began)
			if !began.Before(nextSweep) {
				nextSweep = began.Add(c.cfg.ClaimAfter)
				if err := c.removeIdleConsumers(); err != nil {
					c.failures.log(c.work, c.logger, "idle consumers not removed", cause(err))
				}
			}
			if c.stopping() {
				break
			}
		}

		began = time.Now()
		messages, err := c.read()
		if err != nil {
			failed("events not consumed", err)
			continue
		}
		wait = firstRetry
		c.handle(messages, began)
		// A full batch means that more is waiting.
		if len(messages) < c.cfg.BatchSize && cursor == firstID {
			c.sleep(time.Until(began.Add(c.cfg.BatchWait)))
		}
	}
	if c.work.Err() == nil {
		// Only if nothing is pending. Otherwise it is removed once taken over.
		if err := c.removeSelf(); err != nil {
			c.failures.log(c.work, c.logger, "consumer not removed", cause(err))
		}
	}
}

// createGroup creates the group, and the stream if there is none. The group
// starts at the beginning of the stream, so that what was published before it
// is consumed too.
func (c *Consumer) createGroup() error {
	ctx, cancel := c.call()
	defer cancel()
	err := c.client.XGroupCreateMkStream(ctx, stream.Key, group, "0").Err()
	if err != nil && strings.HasPrefix(err.Error(), "BUSYGROUP") {
		return nil
	}
	return err
}

// read takes new messages, without blocking: a blocked read would hold up a
// shutdown, and what it was answering would wait to be taken over.
func (c *Consumer) read() ([]goredis.XMessage, error) {
	ctx, cancel := c.readCall()
	defer cancel()
	streams, err := c.reader.XReadGroup(ctx, &goredis.XReadGroupArgs{
		Group: group, Consumer: c.name, Streams: []string{stream.Key, ">"},
		Count: int64(c.cfg.BatchSize), Block: -1,
	}).Result()
	//nolint:errorlint // go-redis returns it bare.
	if err == goredis.Nil {
		return nil, nil
	}
	if err != nil || len(streams) == 0 {
		return nil, err
	}
	return streams[0].Messages, nil
}

// claim takes over messages delivered at least ClaimAfter ago, its own ones
// included. Redis forgets those that are not in the stream anymore.
func (c *Consumer) claim(cursor string) ([]goredis.XMessage, string, error) {
	ctx, cancel := c.readCall()
	defer cancel()
	return c.reader.XAutoClaim(ctx, &goredis.XAutoClaimArgs{
		Stream: stream.Key, Group: group, Consumer: c.name,
		MinIdle: c.cfg.ClaimAfter, Start: cursor, Count: int64(c.cfg.BatchSize),
	}).Result()
}

// watchPending keeps the gauge of pending events, apart from the loop, which a
// database that is down holds up.
func (c *Consumer) watchPending() {
	for {
		ctx, cancel := c.call()
		n, err := c.client.XLen(ctx, stream.Key).Result()
		cancel()
		if err != nil {
			c.failures.log(c.work, c.logger, "pending events not counted", cause(err))
		} else {
			c.metrics.EventsPending(int(n))
		}
		if !c.sleep(pendingEvery) {
			return
		}
	}
}
