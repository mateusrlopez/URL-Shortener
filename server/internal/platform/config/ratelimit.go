package config

import (
	"strconv"
	"time"
)

// RateLimit is what limits the authentication routes and the creation of links
// (ADR 0007).
type RateLimit struct {
	// AuthRequests is how many requests each authentication route accepts from
	// one IP in any AuthWindow.
	AuthRequests int
	AuthWindow   time.Duration
	// LinkRequests is how many creation requests one account can make in any
	// LinkWindow.
	LinkRequests int
	LinkWindow   time.Duration
	// Timeout limits a call of the limiter to redis-state, apart from that of
	// the event publisher.
	Timeout time.Duration
	// PoolSize is how many connections to redis-state the limiter has of its
	// own.
	PoolSize int
	// LocalCounters is how many counters the memory of an instance holds while
	// redis-state is down.
	LocalCounters int
}

// The ranges. A counter keeps the time of each request it accepted, which
// bounds the limit.
const (
	maxLimit         = 10_000
	minWindow        = time.Second
	maxWindow        = 24 * time.Hour
	maxLimiterPool   = 1000
	maxLocalCounters = 1_000_000
)

// loadRateLimit reads the settings, with their defaults.
func loadRateLimit(lookup func(string) (string, bool), invalid func(name, rule string)) RateLimit {
	c := RateLimit{
		AuthRequests: 5, AuthWindow: 15 * time.Minute,
		LinkRequests: 20, LinkWindow: time.Hour,
		Timeout: 50 * time.Millisecond, PoolSize: 10, LocalCounters: 10_000,
	}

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
	count("RATE_LIMIT_AUTH_REQUESTS", maxLimit, &c.AuthRequests)
	duration("RATE_LIMIT_AUTH_WINDOW", minWindow, maxWindow, "must be a duration from 1s to 24h, such as 15m", &c.AuthWindow)
	count("RATE_LIMIT_LINK_REQUESTS", maxLimit, &c.LinkRequests)
	duration("RATE_LIMIT_LINK_WINDOW", minWindow, maxWindow, "must be a duration from 1s to 24h, such as 1h", &c.LinkWindow)
	duration("RATE_LIMIT_REDIS_TIMEOUT", minRedisTimeout, maxRedisTimeout, "must be a duration from 1ms to 500ms, such as 50ms", &c.Timeout)
	count("RATE_LIMIT_REDIS_POOL_SIZE", maxLimiterPool, &c.PoolSize)
	count("RATE_LIMIT_LOCAL_COUNTERS", maxLocalCounters, &c.LocalCounters)
	return c
}
