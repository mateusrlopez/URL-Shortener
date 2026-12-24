package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLoadProtectionValues(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"DATABASE_URL":                 databaseURL,
		"REDIS_CACHE_BREAKER_FAILURES": "1000",
		"REDIS_CACHE_BREAKER_PAUSE":    "10ms",
		"REDIRECT_READ_LIMIT":          "1",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Protection{BreakerFailures: 1000, BreakerPause: 10 * time.Millisecond, ReadLimit: 1}
	if cfg.Protection != want {
		t.Errorf("Protection = %+v, want %+v", cfg.Protection, want)
	}
}

// AC-OPS-07: a value that would turn a protection off is refused, and the
// message names the variable and not the value.
func TestLoadRejectsProtectionSettings(t *testing.T) {
	const value = "s3cr3t-value"
	tests := map[string][]string{
		"REDIS_CACHE_BREAKER_FAILURES": {"", "0", "-1", "1.5", "1001", value},
		"REDIS_CACHE_BREAKER_PAUSE":    {"", "0", "-1s", "9ms", "61s", "1", value},
		"REDIRECT_READ_LIMIT":          {"", "0", "-1", "1.5", "10001", "99999999999999999999", value},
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
