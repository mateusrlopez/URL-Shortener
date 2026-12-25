package config

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// redisAddr is the other variable without a default.
const redisAddr = "redis-cache:6379"

const redisStateAddr = "redis-state:6379"

// jwtSecret is the other one, of exactly the smallest size.
const jwtSecret = "0123456789abcdef0123456789abcdef"

const blocklistFile = "blocklist.txt"

// env gives vars, and a REDIS_CACHE_ADDR, a JWT_SECRET, a REDIS_STATE_ADDR and
// a BLOCKLIST_FILE when they have none.
func env(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		if !ok && name == "REDIS_CACHE_ADDR" {
			return redisAddr, true
		}
		if !ok && name == "JWT_SECRET" {
			return jwtSecret, true
		}
		if !ok && name == "REDIS_STATE_ADDR" {
			return redisStateAddr, true
		}
		if !ok && name == "BLOCKLIST_FILE" {
			return blocklistFile, true
		}
		return v, ok
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(map[string]string{"DATABASE_URL": databaseURL}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{
		HTTPAddr:        ":8080",
		MetricsAddr:     "127.0.0.1:9090",
		ShutdownTimeout: 15 * time.Second,
		LogLevel:        slog.LevelInfo,
		Database: Database{
			URL:        NewSecret(databaseURL),
			Redirect:   Pool{MaxConns: 10, Timeout: 500 * time.Millisecond},
			Management: Pool{MaxConns: 10, Timeout: 5 * time.Second},

			Events: Pool{MaxConns: 4, Timeout: 10 * time.Second},
		},
		AppURL:     "http://app.localhost:8080",
		Mail:       Mail{SMTPAddr: "localhost:1025", From: "no-reply@app.localhost"},
		Links:      Links{ShortURL: "http://s.localhost:8080", BlocklistFile: blocklistFile},
		RedisCache: Redis{Addr: redisAddr, PoolSize: 20, Timeout: 50 * time.Millisecond},
		Protection: Protection{BreakerFailures: 10, BreakerPause: time.Second, ReadLimit: 100},
		JWTSecret:  NewSecret(jwtSecret),
		RedisState: Redis{Addr: redisStateAddr, PoolSize: 10, Timeout: 500 * time.Millisecond},
		Ingest:     Ingest{BufferSize: 10_000, BatchSize: 500, BatchWait: 100 * time.Millisecond, StreamCap: 100_000},

		Consumer: Consumer{BatchSize: 1000, BatchWait: 500 * time.Millisecond, ClaimAfter: 30 * time.Second, MaxDeliveries: 5},

		PartitionInterval: time.Hour,

		RateLimit: RateLimit{AuthRequests: 5, AuthWindow: 15 * time.Minute,
			LinkRequests: 20, LinkWindow: time.Hour,
			Timeout: 50 * time.Millisecond, PoolSize: 10, LocalCounters: 10_000},
	}
	if cfg != want {
		t.Errorf("Load = %+v, want %+v", cfg, want)
	}
}

func TestLoadValues(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"HTTP_ADDR":        "127.0.0.1:0",
		"METRICS_ADDR":     "[::1]:0",
		"SHUTDOWN_TIMEOUT": "2s",
		"LOG_LEVEL":        "debug",
		"DATABASE_URL":     databaseURL,
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{
		Database: Database{
			URL:        NewSecret(databaseURL),
			Redirect:   Pool{MaxConns: 10, Timeout: 500 * time.Millisecond},
			Management: Pool{MaxConns: 10, Timeout: 5 * time.Second},

			Events: Pool{MaxConns: 4, Timeout: 10 * time.Second},
		},
		HTTPAddr:        "127.0.0.1:0",
		MetricsAddr:     "[::1]:0",
		ShutdownTimeout: 2 * time.Second,
		LogLevel:        slog.LevelDebug,
		AppURL:          "http://app.localhost:8080",
		Mail:            Mail{SMTPAddr: "localhost:1025", From: "no-reply@app.localhost"},
		Links:           Links{ShortURL: "http://s.localhost:8080", BlocklistFile: blocklistFile},
		RedisCache:      Redis{Addr: redisAddr, PoolSize: 20, Timeout: 50 * time.Millisecond},
		Protection:      Protection{BreakerFailures: 10, BreakerPause: time.Second, ReadLimit: 100},
		JWTSecret:       NewSecret(jwtSecret),
		RedisState:      Redis{Addr: redisStateAddr, PoolSize: 10, Timeout: 500 * time.Millisecond},
		Ingest:          Ingest{BufferSize: 10_000, BatchSize: 500, BatchWait: 100 * time.Millisecond, StreamCap: 100_000},

		Consumer: Consumer{BatchSize: 1000, BatchWait: 500 * time.Millisecond, ClaimAfter: 30 * time.Second, MaxDeliveries: 5},

		PartitionInterval: time.Hour,

		RateLimit: RateLimit{AuthRequests: 5, AuthWindow: 15 * time.Minute,
			LinkRequests: 20, LinkWindow: time.Hour,
			Timeout: 50 * time.Millisecond, PoolSize: 10, LocalCounters: 10_000},
	}
	if cfg != want {
		t.Errorf("Load = %+v, want %+v", cfg, want)
	}
}

func TestLoadReportsEveryProblemWithoutValues(t *testing.T) {
	const secret = "s3cr3t-value"
	_, err := Load(env(map[string]string{
		"HTTP_ADDR":        secret,
		"METRICS_ADDR":     "localhost:" + secret,
		"SHUTDOWN_TIMEOUT": secret,
		"LOG_LEVEL":        secret,
		"DATABASE_URL":     databaseURL,
	}))

	var invalid *Error
	if !errors.As(err, &invalid) {
		t.Fatalf("Load error = %v, want *Error", err)
	}
	if len(invalid.Problems) != 4 {
		t.Errorf("got %d problems, want 4: %q", len(invalid.Problems), invalid.Problems)
	}
	for _, name := range []string{"HTTP_ADDR", "METRICS_ADDR", "SHUTDOWN_TIMEOUT", "LOG_LEVEL"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not mention %s: %v", name, err)
		}
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error prints a value: %v", err)
	}
}

func TestLoadRejects(t *testing.T) {
	tests := map[string]map[string]string{
		"empty address":        {"HTTP_ADDR": ""},
		"address without port": {"HTTP_ADDR": "localhost"},
		"port out of range":    {"HTTP_ADDR": ":65536"},
		"named port":           {"METRICS_ADDR": ":http"},
		"same port":            {"HTTP_ADDR": ":9000", "METRICS_ADDR": "127.0.0.1:9000"},
		"zero timeout":         {"SHUTDOWN_TIMEOUT": "0s"},
		"negative timeout":     {"SHUTDOWN_TIMEOUT": "-1s"},
		"timeout without unit": {"SHUTDOWN_TIMEOUT": "15"},
		"empty log level":      {"LOG_LEVEL": ""},
	}
	for name, vars := range tests {
		t.Run(name, func(t *testing.T) {
			vars["DATABASE_URL"] = databaseURL
			if _, err := Load(env(vars)); err == nil {
				t.Errorf("Load(%v) succeeded, want an error", vars)
			}
		})
	}
}
