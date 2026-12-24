package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// AC-EVT-07: the cap, like the buffer and the batch, can be configured.
func TestLoadIngestValues(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"DATABASE_URL":          databaseURL,
		"REDIS_STATE_ADDR":      "[::1]:6381",
		"REDIS_STATE_POOL_SIZE": "4",
		"REDIS_STATE_TIMEOUT":   "200ms",
		"EVENT_BUFFER_SIZE":     "1000000",
		"EVENT_BATCH_SIZE":      "10000",
		"EVENT_BATCH_WAIT":      "1s",
		"EVENT_STREAM_CAP":      "1",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if want := (Redis{Addr: "[::1]:6381", PoolSize: 4, Timeout: 200 * time.Millisecond}); cfg.RedisState != want {
		t.Errorf("RedisState = %+v, want %+v", cfg.RedisState, want)
	}
	want := Ingest{BufferSize: 1_000_000, BatchSize: 10_000, BatchWait: time.Second, StreamCap: 1}
	if cfg.Ingest != want {
		t.Errorf("Ingest = %+v, want %+v", cfg.Ingest, want)
	}
}

// The address of redis-state is required, as that of redis-cache is.
func TestLoadRequiresRedisStateAddress(t *testing.T) {
	_, err := Load(env(map[string]string{"DATABASE_URL": databaseURL, "REDIS_STATE_ADDR": ""}))
	var invalid *Error
	if !errors.As(err, &invalid) || len(invalid.Problems) != 1 ||
		!strings.HasPrefix(invalid.Problems[0], "REDIS_STATE_ADDR is required") {
		t.Errorf("Load error = %v, want REDIS_STATE_ADDR alone", err)
	}
}

func TestLoadRejectsIngestSettings(t *testing.T) {
	const value = "s3cr3t-value"
	tests := map[string][]string{
		"REDIS_STATE_TIMEOUT": {"", "501ms", value},
		"EVENT_BUFFER_SIZE":   {"", "0", "-1", "1.5", "1000001", value},
		"EVENT_BATCH_SIZE":    {"", "0", "10001", value},
		"EVENT_BATCH_WAIT":    {"", "0", "999us", "1001ms", "100", value},
		"EVENT_STREAM_CAP":    {"", "0", "10000001", value},
	}
	for name, values := range tests {
		for _, v := range values {
			_, err := Load(env(map[string]string{"DATABASE_URL": databaseURL, name: v}))
			var invalid *Error
			if !errors.As(err, &invalid) || len(invalid.Problems) != 1 || !strings.HasPrefix(invalid.Problems[0], name+" ") {
				t.Errorf("%s=%q: error = %v", name, v, err)
				continue
			}
			if strings.Contains(err.Error(), value) {
				t.Errorf("%s: error prints the value: %v", name, err)
			}
		}
	}
}
