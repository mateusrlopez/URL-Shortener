package config

import (
	"strconv"
	"time"
)

// Protection is what keeps the redirect working when redis-cache fails.
type Protection struct {
	// BreakerFailures is how many failures of redis-cache in a row open its
	// circuit breaker.
	BreakerFailures int
	// BreakerPause is how long the breaker stays open before a request probes
	// redis-cache.
	BreakerPause time.Duration
	// ReadLimit is how many database reads for redirects may run at once.
	ReadLimit int
}

// The ranges. Outside them a protection would in practice be off, or the cache
// would be.
const (
	maxBreakerFailures = 1000
	minBreakerPause    = 10 * time.Millisecond
	maxBreakerPause    = time.Minute
	maxReadLimit       = 10000
)

// loadProtection reads the settings, with their defaults.
func loadProtection(lookup func(string) (string, bool), invalid func(name, rule string)) Protection {
	// The values of docs/architecture.md, to be calibrated.
	p := Protection{BreakerFailures: 10, BreakerPause: time.Second, ReadLimit: 100}

	count := func(name string, highest int, dst *int) {
		if v, set := lookup(name); set {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > highest {
				invalid(name, "must be an integer from 1 to "+strconv.Itoa(highest))
			}
			*dst = n
		}
	}
	count("REDIS_CACHE_BREAKER_FAILURES", maxBreakerFailures, &p.BreakerFailures)
	if v, set := lookup("REDIS_CACHE_BREAKER_PAUSE"); set {
		d, err := time.ParseDuration(v)
		if err != nil || d < minBreakerPause || d > maxBreakerPause {
			invalid("REDIS_CACHE_BREAKER_PAUSE", "must be a duration from 10ms to 1m, such as 1s")
		}
		p.BreakerPause = d
	}
	count("REDIRECT_READ_LIMIT", maxReadLimit, &p.ReadLimit)
	return p
}
