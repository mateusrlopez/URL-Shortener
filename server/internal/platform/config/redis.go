package config

import "time"

// Redis is how to reach one Redis server.
type Redis struct {
	// Addr is host:port.
	Addr     string
	PoolSize int
	// Timeout limits each call.
	Timeout time.Duration
}

// The range of a Redis time limit. A redirect has 1.5 s in all, and the limit
// must stay well below that.
const (
	minRedisTimeout = time.Millisecond
	maxRedisTimeout = 500 * time.Millisecond
)
