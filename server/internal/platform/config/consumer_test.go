package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// consumerEnv is a valid environment with more on top of it.
func consumerEnv(more map[string]string) func(string) (string, bool) {
	env := map[string]string{
		"DATABASE_URL":     "postgres://user@localhost/db",
		"REDIS_CACHE_ADDR": "localhost:6379",
		"REDIS_STATE_ADDR": "localhost:6380",
		"JWT_SECRET":       "a fictitious secret of at least 32 bytes",
		"BLOCKLIST_FILE":   "blocklist.txt",
	}
	for name, value := range more {
		env[name] = value
	}
	return func(name string) (string, bool) {
		value, ok := env[name]
		return value, ok
	}
}

func TestConsumerSettings(t *testing.T) {
	cfg, err := Load(consumerEnv(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := Consumer{BatchSize: 1000, BatchWait: 500 * time.Millisecond, ClaimAfter: 30 * time.Second, MaxDeliveries: 5}
	if cfg.Consumer != want {
		t.Errorf("defaults = %+v, want %+v", cfg.Consumer, want)
	}

	cfg, err = Load(consumerEnv(map[string]string{
		"EVENT_CONSUMER_BATCH_SIZE": "7", "EVENT_CONSUMER_BATCH_WAIT": "1s",
		"EVENT_CONSUMER_CLAIM_AFTER": "100ms", "EVENT_CONSUMER_MAX_DELIVERIES": "2",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want = Consumer{BatchSize: 7, BatchWait: time.Second, ClaimAfter: 100 * time.Millisecond, MaxDeliveries: 2}
	if cfg.Consumer != want {
		t.Errorf("set = %+v, want %+v", cfg.Consumer, want)
	}
}

func TestInvalidConsumerSettings(t *testing.T) {
	for name, values := range map[string][]string{
		"EVENT_CONSUMER_BATCH_SIZE":     {"", "0", "5001", "x"},
		"EVENT_CONSUMER_BATCH_WAIT":     {"", "0s", "2s", "1"},
		"EVENT_CONSUMER_CLAIM_AFTER":    {"", "99ms", "2h"},
		"EVENT_CONSUMER_MAX_DELIVERIES": {"", "0", "101"},
	} {
		for _, value := range values {
			_, err := Load(consumerEnv(map[string]string{name: value}))
			var invalid *Error
			if !errors.As(err, &invalid) || len(invalid.Problems) != 1 || !strings.HasPrefix(invalid.Problems[0], name) {
				t.Errorf("%s=%q: error = %v", name, value, err)
			}
		}
	}
}
