package config

import "time"

// The range of the interval between two runs of the routine of the event
// partitions.
const (
	minPartitionInterval = time.Second
	maxPartitionInterval = 24 * time.Hour
)

// loadPartitionInterval reads the setting, with its default.
func loadPartitionInterval(lookup func(string) (string, bool), invalid func(name, rule string)) time.Duration {
	// The value of docs/architecture.md, to be calibrated.
	interval := time.Hour
	if v, set := lookup("EVENTS_PARTITION_INTERVAL"); set {
		d, err := time.ParseDuration(v)
		if err != nil || d < minPartitionInterval || d > maxPartitionInterval {
			invalid("EVENTS_PARTITION_INTERVAL", "must be a duration from 1s to 24h, such as 1h")
		}
		interval = d
	}
	return interval
}
