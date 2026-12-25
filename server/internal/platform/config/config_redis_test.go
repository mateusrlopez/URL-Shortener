package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLoadRedisValues(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"DATABASE_URL":          databaseURL,
		"REDIS_CACHE_ADDR":      "[::1]:6380",
		"REDIS_CACHE_POOL_SIZE": "3",
		"REDIS_CACHE_TIMEOUT":   "500ms",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if want := (Redis{Addr: "[::1]:6380", PoolSize: 3, Timeout: 500 * time.Millisecond}); cfg.RedisCache != want {
		t.Errorf("RedisCache = %+v, want %+v", cfg.RedisCache, want)
	}
}

// The address is required, as DATABASE_URL is.
func TestLoadRequiresRedisAddress(t *testing.T) {
	_, err := Load(func(name string) (string, bool) {
		if name == "REDIS_STATE_ADDR" {
			return redisStateAddr, true
		}
		if name == "BLOCKLIST_FILE" {
			return blocklistFile, true
		}
		return databaseURL, name == "DATABASE_URL"
	})
	var invalid *Error
	if !errors.As(err, &invalid) || len(invalid.Problems) != 1 || !strings.HasPrefix(invalid.Problems[0], "REDIS_CACHE_ADDR is required") {
		t.Errorf("Load error = %v, want REDIS_CACHE_ADDR alone", err)
	}
}

func TestLoadRejectsRedisSettings(t *testing.T) {
	const value = "s3cr3t-value"
	tests := map[string][]string{
		"REDIS_CACHE_ADDR":      {"", value, "redis", ":6379", "redis:", "redis:0", "redis:65536", "redis://redis:6379"},
		"REDIS_CACHE_POOL_SIZE": {"", "0", "-1", "1.5", "2147483648", value},
		"REDIS_CACHE_TIMEOUT":   {"", "0", "-1s", "999us", "501ms", "50", value},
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
