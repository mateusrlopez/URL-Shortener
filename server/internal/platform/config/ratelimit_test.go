package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// AC-LIM-01, AC-LIM-02: without any setting, the limits of the requirements
// apply.
func TestLoadRateLimitDefaults(t *testing.T) {
	cfg, err := Load(env(map[string]string{"DATABASE_URL": databaseURL}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := RateLimit{
		AuthRequests: 5, AuthWindow: 15 * time.Minute,
		LinkRequests: 20, LinkWindow: time.Hour,
		Timeout: 50 * time.Millisecond, PoolSize: 10, LocalCounters: 10_000,
	}
	if cfg.RateLimit != want {
		t.Errorf("RateLimit = %+v, want %+v", cfg.RateLimit, want)
	}
}

// AC-LIM-05: every value is a setting.
func TestLoadRateLimitValues(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"DATABASE_URL":               databaseURL,
		"RATE_LIMIT_AUTH_REQUESTS":   "10000",
		"RATE_LIMIT_AUTH_WINDOW":     "1s",
		"RATE_LIMIT_LINK_REQUESTS":   "1",
		"RATE_LIMIT_LINK_WINDOW":     "24h",
		"RATE_LIMIT_REDIS_TIMEOUT":   "500ms",
		"RATE_LIMIT_REDIS_POOL_SIZE": "1",
		"RATE_LIMIT_LOCAL_COUNTERS":  "7",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := RateLimit{
		AuthRequests: 10_000, AuthWindow: time.Second,
		LinkRequests: 1, LinkWindow: 24 * time.Hour,
		Timeout: 500 * time.Millisecond, PoolSize: 1, LocalCounters: 7,
	}
	if cfg.RateLimit != want {
		t.Errorf("RateLimit = %+v, want %+v", cfg.RateLimit, want)
	}
}

// A value that would turn the limit off is refused.
func TestLoadRejectsRateLimitSettings(t *testing.T) {
	const value = "s3cr3t-value"
	tests := map[string][]string{
		"RATE_LIMIT_AUTH_REQUESTS":   {"", "0", "-1", "1.5", "10001", value},
		"RATE_LIMIT_AUTH_WINDOW":     {"", "0", "-1m", "999ms", "25h", "15", value},
		"RATE_LIMIT_LINK_REQUESTS":   {"", "0", "-1", "1.5", "10001", value},
		"RATE_LIMIT_LINK_WINDOW":     {"", "0", "-1h", "999ms", "24h1ms", "1", value},
		"RATE_LIMIT_REDIS_TIMEOUT":   {"", "0", "501ms", value},
		"RATE_LIMIT_REDIS_POOL_SIZE": {"", "0", "1001", value},
		"RATE_LIMIT_LOCAL_COUNTERS":  {"", "0", "1000001", value},
	}
	for name, values := range tests {
		for _, v := range values {
			_, err := Load(env(map[string]string{"DATABASE_URL": databaseURL, name: v}))

			var invalid *Error
			if !errors.As(err, &invalid) {
				t.Errorf("%s=%q: error = %v, want *Error", name, v, err)
				continue
			}
			if len(invalid.Problems) != 1 || !strings.HasPrefix(invalid.Problems[0], name+" ") {
				t.Errorf("%s=%q: problems = %q", name, v, invalid.Problems)
			}
			if strings.Contains(err.Error(), value) {
				t.Errorf("%s: error prints the value: %v", name, err)
			}
		}
	}
}
