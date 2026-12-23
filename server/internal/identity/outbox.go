package identity

import (
	"context"
	"sync"
	"sync/atomic"
)

const (
	// queueSize is how many messages wait to be sent, beyond those being sent.
	queueSize = 100
	// senders is how many messages are sent at the same time.
	senders = 2
)

// outbox is a bounded queue of email with a fixed number of workers. It is in
// memory: a crash loses what is in it.
type outbox struct {
	messages chan message
	// mu keeps add from sending on the queue while close closes it.
	mu      sync.RWMutex
	closed  bool
	workers sync.WaitGroup
	// stop ends the context of the workers.
	stop    context.CancelFunc
	dropped atomic.Int64
}

func newOutbox(parent context.Context, deliver func(context.Context, message)) *outbox {
	// Only close ends the workers: the signal that starts a shutdown must not
	// interrupt the email that close is there to send.
	ctx, stop := context.WithCancel(context.WithoutCancel(parent))
	o := &outbox{messages: make(chan message, queueSize), stop: stop}
	for range senders {
		o.workers.Go(func() {
			for msg := range o.messages {
				if ctx.Err() != nil {
					o.dropped.Add(1)
					continue
				}
				deliver(ctx, msg)
			}
		})
	}
	return o
}

// add queues msg, without waiting. It reports false when the queue is full or
// closed.
func (o *outbox) add(msg message) bool {
	o.mu.RLock()
	defer o.mu.RUnlock()
	if o.closed {
		return false
	}
	select {
	case o.messages <- msg:
		return true
	default:
		return false
	}
}

// close stops taking messages and waits for the queued ones to be sent. When
// ctx is done first, it interrupts the sending and drops the rest. It returns
// how many were dropped from the queue.
func (o *outbox) close(ctx context.Context) int {
	o.mu.Lock()
	if !o.closed {
		o.closed = true
		close(o.messages)
	}
	o.mu.Unlock()

	done := make(chan struct{})
	go func() {
		o.workers.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		// Every step of a delivery ends with this context.
		o.stop()
		<-done
	}
	o.stop()
	return int(o.dropped.Load())
}
