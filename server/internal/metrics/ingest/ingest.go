// Package ingest takes the events of the redirect: it keeps them in a bounded
// buffer and publishes them in batches to the stream in redis-state, without
// ever making the redirect wait. Every event that does not reach the stream is
// counted once, by where and why it was dropped.
package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/stream"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
)

// Metrics counts what happens to the events. Each event given to Record is
// exactly one of accepted, dropped as full or dropped as closed. Each accepted
// one ends as exactly one of published, dropped by the stream, as full or
// failed, or dropped at shutdown.
type Metrics interface {
	EventAccepted()
	EventsDroppedBufferFull(n int)
	EventsDroppedBufferClosed(n int)
	EventsDroppedBufferShutdown(n int)
	EventsPublished(n int)
	EventsDroppedStreamFull(n int)
	EventsDroppedStreamFailed(n int)
	// EventsPending takes the length of the stream after a publication.
	EventsPending(n int)
}

// publishScript adds to the stream what fits under its cap, all at once, and
// rejects the rest. Its arguments are the cap, the number of values of each
// entry and then the entries. It returns how many it added and the length of
// the stream.
//
// In a Redis out of memory, the first XADD is refused and nothing is added.
// Past the first write, Redis lets a script finish.
const publishScript = `
local length = redis.call('XLEN', KEYS[1])
local cap = tonumber(ARGV[1])
local width = tonumber(ARGV[2])
local added = 0
for first = 3, #ARGV, width do
	if length + added >= cap then break end
	redis.call('XADD', KEYS[1], '*', unpack(ARGV, first, first + width - 1))
	added = added + 1
end
return {added, length + added}
`

// errAbandoned is why a call that the shutdown did not wait for failed.
var errAbandoned = errors.New("not waited for at shutdown")

// Publisher buffers events and publishes them.
type Publisher struct {
	client  *redis.Client
	timeout time.Duration
	cfg     config.Ingest
	metrics Metrics
	logger  *slog.Logger
	// now is time.Now outside tests.
	now func() time.Time

	// mu keeps the buffer from getting an event after Close started to empty
	// it. It is never held during I/O, and never while waiting on the buffer.
	mu     sync.RWMutex
	closed bool
	buffer chan store.Event

	close sync.Once
	// stop asks for what is buffered to be published, abandon for no more
	// waiting, and done says that nothing is left to do.
	stop, abandon, done chan struct{}

	failures report
}

// New returns a Publisher that publishes to client, each call taking at most
// timeout. It runs until Close. It does not connect, so a redis-state that is
// down neither fails nor delays it. The calls keep the values of ctx and not its
// end, so that the shutdown it may signal does not stop them.
func New(ctx context.Context, client *redis.Client, timeout time.Duration, cfg config.Ingest, metrics Metrics, logger *slog.Logger) *Publisher {
	p := &Publisher{
		client: client, timeout: timeout, cfg: cfg, metrics: metrics, logger: logger, now: time.Now,
		buffer: make(chan store.Event, cfg.BufferSize),
		stop:   make(chan struct{}), abandon: make(chan struct{}), done: make(chan struct{}),
	}
	go p.run(context.WithoutCancel(ctx))
	return p
}

// Record makes the event of one visit that resulted in a redirect, and buffers
// it. It never waits: an event that finds the buffer full is dropped. referrer,
// userAgent and realIP are the raw headers, empty when absent.
func (p *Publisher) Record(link links.ID, referrer, userAgent, realIP string) {
	event := newEvent(p.now(), link, referrer, userAgent, realIP)

	// Fails only while Close holds the lock to set closed.
	if !p.mu.TryRLock() {
		p.metrics.EventsDroppedBufferClosed(1)
		return
	}
	defer p.mu.RUnlock()
	if p.closed {
		p.metrics.EventsDroppedBufferClosed(1)
		return
	}
	select {
	case p.buffer <- event:
		p.metrics.EventAccepted()
	default:
		p.metrics.EventsDroppedBufferFull(1)
	}
}

// Close publishes what is buffered and ends the Publisher. When ctx is done it
// stops waiting: what was not published by then is counted as dropped, and is
// in the error. An event recorded from now on is dropped and counted.
func (p *Publisher) Close(ctx context.Context) {
	p.close.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		// Before stop, when there is no time left at all, so that no call is
		// started.
		if ctx.Err() != nil {
			close(p.abandon)
		} else {
			defer context.AfterFunc(ctx, func() { close(p.abandon) })()
		}
		close(p.stop)
		<-p.done
	})
}

// run gathers batches, and publishes each one when it is full or old enough.
func (p *Publisher) run(ctx context.Context) {
	defer close(p.done)
	batch := make([]store.Event, 0, p.cfg.BatchSize)
	// Runs while the batch has events.
	age := time.NewTimer(p.cfg.BatchWait)
	age.Stop()
	flush := func() {
		age.Stop()
		p.publish(ctx, batch)
		batch = batch[:0]
	}
	add := func(event store.Event) {
		if len(batch) == 0 {
			age.Reset(p.cfg.BatchWait)
		}
		batch = append(batch, event)
		if len(batch) == p.cfg.BatchSize {
			flush()
		}
	}
	for {
		select {
		case event := <-p.buffer:
			add(event)
		case <-age.C:
			flush()
		case <-p.stop:
			// Nothing else gets into the buffer.
			for {
				if p.abandoned() {
					if left := len(batch) + len(p.buffer); left > 0 {
						p.metrics.EventsDroppedBufferShutdown(left)
						p.logger.Warn("events dropped at shutdown", "count", left)
					}
					return
				}
				select {
				case event := <-p.buffer:
					add(event)
				default:
					if len(batch) > 0 {
						flush()
					}
					return
				}
			}
		}
	}
}

func (p *Publisher) abandoned() bool {
	select {
	case <-p.abandon:
		return true
	default:
		return false
	}
}

// publish sends one batch and counts what became of each of its events. A batch
// that fails is not sent again, even if Redis may have stored it (ADR 0004).
func (p *Publisher) publish(ctx context.Context, batch []store.Event) {
	if p.abandoned() {
		p.metrics.EventsDroppedBufferShutdown(len(batch))
		return
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	args := make([]any, 0, 2+len(batch)*stream.Fields)
	args = append(args, p.cfg.StreamCap, stream.Fields)
	for _, event := range batch {
		args = stream.Encode(args, event)
	}

	type result struct {
		reply []int64
		err   error
	}
	// Apart, so that a shutdown past its limit does not wait for the call,
	// which ends by its own.
	results := make(chan result, 1)
	go func() {
		defer cancel()
		// EVAL sends the script itself, so a restarted Redis that lost its
		// scripts needs no second call.
		reply, err := p.client.Eval(ctx, publishScript, []string{stream.Key}, args...).Int64Slice()
		if err == nil && len(reply) != 2 {
			err = fmt.Errorf("publish answered %d values", len(reply))
		}
		results <- result{reply, err}
	}()

	var r result
	select {
	case r = <-results:
	case <-p.abandon:
		r.err = errAbandoned
	}
	if r.err != nil {
		p.metrics.EventsDroppedStreamFailed(len(batch))
		p.failures.log(ctx, p.logger, r.err)
		return
	}
	added := int(r.reply[0])
	p.metrics.EventsPublished(added)
	p.metrics.EventsDroppedStreamFull(len(batch) - added)
	p.metrics.EventsPending(int(r.reply[1]))
}
