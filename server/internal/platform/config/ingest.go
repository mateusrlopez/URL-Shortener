package config

import (
	"strconv"
	"time"
)

// Ingest is how events get from the redirect to the stream.
type Ingest struct {
	// BufferSize is how many events may wait to be published.
	BufferSize int
	// A batch is published when it has BatchSize events, or BatchWait after
	// its first one.
	BatchSize int
	BatchWait time.Duration
	// StreamCap is how many events the stream may hold.
	StreamCap int
}

// The ranges. A batch is one script, which holds redis-state while it runs, and
// has to fit in one publishing call of 500 ms also with long headers: batches of
// 10,000 such events mostly did not. An event has to show up in the metrics
// within 2 s (AC-EVT-04).
const (
	maxBufferSize = 1_000_000
	maxBatchSize  = 2_000
	minBatchWait  = time.Millisecond
	maxBatchWait  = time.Second
	maxStreamCap  = 10_000_000
)

// loadIngest reads the settings, with their defaults.
func loadIngest(lookup func(string) (string, bool), invalid func(name, rule string)) Ingest {
	// The values of docs/architecture.md, to be calibrated.
	c := Ingest{BufferSize: 10_000, BatchSize: 500, BatchWait: 100 * time.Millisecond, StreamCap: 100_000}

	count := func(name string, highest int, dst *int) {
		if v, set := lookup(name); set {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > highest {
				invalid(name, "must be an integer from 1 to "+strconv.Itoa(highest))
			}
			*dst = n
		}
	}
	count("EVENT_BUFFER_SIZE", maxBufferSize, &c.BufferSize)
	count("EVENT_BATCH_SIZE", maxBatchSize, &c.BatchSize)
	if v, set := lookup("EVENT_BATCH_WAIT"); set {
		d, err := time.ParseDuration(v)
		if err != nil || d < minBatchWait || d > maxBatchWait {
			invalid("EVENT_BATCH_WAIT", "must be a duration from 1ms to 1s, such as 100ms")
		}
		c.BatchWait = d
	}
	count("EVENT_STREAM_CAP", maxStreamCap, &c.StreamCap)
	return c
}
