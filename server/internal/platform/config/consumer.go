package config

import (
	"strconv"
	"time"
)

// Consumer is how events get from the stream to the database.
type Consumer struct {
	// A batch is read when BatchSize events are waiting, or BatchWait after the
	// previous read.
	BatchSize int
	BatchWait time.Duration
	// ClaimAfter is how long after its delivery a message that was not
	// acknowledged is delivered again, to any consumer.
	ClaimAfter time.Duration
	// MaxDeliveries is how many failed deliveries with the database available
	// drop a message.
	MaxDeliveries int
}

// The ranges. An event has to show up in the metrics within 2 s (AC-EVT-04),
// and the ids of a batch go to redis-state in one script.
const (
	maxConsumerBatchSize = 5_000
	minConsumerBatchWait = time.Millisecond
	maxConsumerBatchWait = time.Second
	minClaimAfter        = 100 * time.Millisecond
	maxClaimAfter        = time.Hour
	maxMaxDeliveries     = 100
)

// loadConsumer reads the settings, with their defaults.
func loadConsumer(lookup func(string) (string, bool), invalid func(name, rule string)) Consumer {
	// The values of docs/architecture.md, to be calibrated.
	c := Consumer{BatchSize: 1_000, BatchWait: 500 * time.Millisecond, ClaimAfter: 30 * time.Second, MaxDeliveries: 5}

	count := func(name string, highest int, dst *int) {
		if v, set := lookup(name); set {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > highest {
				invalid(name, "must be an integer from 1 to "+strconv.Itoa(highest))
			}
			*dst = n
		}
	}
	duration := func(name string, lowest, highest time.Duration, rule string, dst *time.Duration) {
		if v, set := lookup(name); set {
			d, err := time.ParseDuration(v)
			if err != nil || d < lowest || d > highest {
				invalid(name, rule)
			}
			*dst = d
		}
	}
	count("EVENT_CONSUMER_BATCH_SIZE", maxConsumerBatchSize, &c.BatchSize)
	duration("EVENT_CONSUMER_BATCH_WAIT", minConsumerBatchWait, maxConsumerBatchWait,
		"must be a duration from 1ms to 1s, such as 500ms", &c.BatchWait)
	duration("EVENT_CONSUMER_CLAIM_AFTER", minClaimAfter, maxClaimAfter,
		"must be a duration from 100ms to 1h, such as 30s", &c.ClaimAfter)
	count("EVENT_CONSUMER_MAX_DELIVERIES", maxMaxDeliveries, &c.MaxDeliveries)
	return c
}
