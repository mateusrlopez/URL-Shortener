// Package config reads the server settings from environment variables and
// validates them at startup.
package config

import (
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Config holds the validated settings.
type Config struct {
	// HTTPAddr is the listen address of the public server.
	HTTPAddr string
	// MetricsAddr is the listen address of the internal server with /metrics.
	MetricsAddr string
	// ShutdownTimeout limits how long in-flight requests may take to finish
	// during shutdown.
	ShutdownTimeout time.Duration
	// LogLevel is the minimum level written to the log.
	LogLevel slog.Level
	// Database is how to reach PostgreSQL.
	Database Database
}

// Database holds the PostgreSQL settings.
type Database struct {
	// URL is the connection string. It holds the password.
	URL Secret
	// Redirect is the pool that resolves links.
	Redirect Pool
	// Management is the pool of accounts, links and dashboard.
	Management Pool
}

// Pool is the size and the time limit of one connection pool.
type Pool struct {
	MaxConns int32
	// Timeout limits each step on the database, see platform/postgres.
	Timeout time.Duration
}

// The range of a pool's time limit. PostgreSQL counts it in milliseconds, and
// takes zero as no limit.
const (
	minPoolTimeout = time.Millisecond
	maxPoolTimeout = 24 * time.Hour
)

// Error reports every invalid setting. Its messages name variables and rules,
// never values, because a value may be a secret.
type Error struct {
	Problems []string
}

func (e *Error) Error() string {
	return "invalid configuration: " + strings.Join(e.Problems, "; ")
}

// Load reads the settings through lookup, which is os.LookupEnv outside tests.
// An unset variable takes its default. A variable that is set must be valid,
// even if empty. On failure the error is an *Error.
func Load(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		HTTPAddr: ":8080",
		// Loopback by default, so that metrics are not exposed by accident.
		MetricsAddr:     "127.0.0.1:9090",
		ShutdownTimeout: 15 * time.Second,
		LogLevel:        slog.LevelInfo,
		// The sizes and limits of docs/architecture.md, to be calibrated.
		Database: Database{
			Redirect:   Pool{MaxConns: 10, Timeout: 500 * time.Millisecond},
			Management: Pool{MaxConns: 10, Timeout: 5 * time.Second},
		},
	}
	var problems []string
	invalid := func(name, rule string) {
		problems = append(problems, name+" "+rule)
	}

	address := func(name string, dst *string) (port int, ok bool) {
		if v, set := lookup(name); set {
			*dst = v
		}
		port, ok = parsePort(*dst)
		if !ok {
			invalid(name, "must be host:port or :port, with a port from 0 to 65535")
		}
		return port, ok
	}
	httpPort, httpOK := address("HTTP_ADDR", &cfg.HTTPAddr)
	metricsPort, metricsOK := address("METRICS_ADDR", &cfg.MetricsAddr)
	// Port 0 asks for any free port, so two of them never collide.
	if httpOK && metricsOK && httpPort != 0 && httpPort == metricsPort {
		invalid("METRICS_ADDR", "must use a port different from HTTP_ADDR")
	}

	if v, set := lookup("SHUTDOWN_TIMEOUT"); set {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			invalid("SHUTDOWN_TIMEOUT", "must be a positive duration, such as 15s")
		}
		cfg.ShutdownTimeout = d
	}

	if v, set := lookup("LOG_LEVEL"); set {
		levels := map[string]slog.Level{
			"debug": slog.LevelDebug,
			"info":  slog.LevelInfo,
			"warn":  slog.LevelWarn,
			"error": slog.LevelError,
		}
		level, ok := levels[v]
		if !ok {
			invalid("LOG_LEVEL", "must be debug, info, warn or error")
		}
		cfg.LogLevel = level
	}

	// The errors of pgx are dropped: they may quote the connection string.
	url, _ := lookup("DATABASE_URL")
	if _, err := pgxpool.ParseConfig(url); err != nil || strings.TrimSpace(url) == "" {
		invalid("DATABASE_URL", "is required and must be a PostgreSQL connection string")
	}
	cfg.Database.URL = NewSecret(url)

	pool := func(prefix string, dst *Pool) {
		if v, set := lookup(prefix + "_MAX_CONNS"); set {
			n, err := strconv.ParseInt(v, 10, 32)
			if err != nil || n <= 0 {
				invalid(prefix+"_MAX_CONNS", "must be a positive integer")
			}
			dst.MaxConns = int32(n)
		}
		if v, set := lookup(prefix + "_TIMEOUT"); set {
			d, err := time.ParseDuration(v)
			if err != nil || d < minPoolTimeout || d > maxPoolTimeout {
				invalid(prefix+"_TIMEOUT", "must be a duration from 1ms to 24h, such as 500ms")
			}
			dst.Timeout = d
		}
	}
	pool("DATABASE_REDIRECT", &cfg.Database.Redirect)
	pool("DATABASE_MANAGEMENT", &cfg.Database.Management)

	if len(problems) > 0 {
		return Config{}, &Error{Problems: problems}
	}
	return cfg, nil
}

func parsePort(addr string) (int, bool) {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return 0, false
	}
	return int(n), true
}
