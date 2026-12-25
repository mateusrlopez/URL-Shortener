// Package config reads the server settings from environment variables and
// validates them at startup.
package config

import (
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"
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
	// AppURL is the public address of the web application, such as
	// http://app.localhost:8080, without a trailing slash. The API answers on
	// its host name only.
	AppURL string
	// Mail is how to send email.
	Mail Mail
	// Links is what creating a link needs.
	Links Links
	// RedisCache is how to reach redis-cache, which holds the link cache.
	RedisCache Redis
	// Protection is what keeps the redirect working when redis-cache fails.
	Protection Protection

	// JWTSecret signs the access tokens.
	JWTSecret Secret

	// RedisState is how to reach redis-state, which holds the event stream.
	// Its Timeout is the one of a publishing call.
	RedisState Redis
	// Ingest is how events get to the stream.
	Ingest Ingest

	// Consumer is how events get from the stream to the database.
	Consumer Consumer

	// PartitionInterval is how long between two runs of the routine that
	// creates and removes the partitions of the events.
	PartitionInterval time.Duration

	// RateLimit is what limits the authentication routes and the creation of
	// links.
	RateLimit RateLimit
}

// Database holds the PostgreSQL settings.
type Database struct {
	// URL is the connection string. It holds the password.
	URL Secret
	// Redirect is the pool that resolves links.
	Redirect Pool
	// Management is the pool of accounts, links and dashboard.
	Management Pool

	// Events is the pool that stores events and removes old ones.
	Events Pool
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

			Events: Pool{MaxConns: 4, Timeout: 10 * time.Second},
		},
		// The local environment, with Mailpit on its own port.
		AppURL: "http://app.localhost:8080",
		Mail:   Mail{SMTPAddr: "localhost:1025", From: "no-reply@app.localhost"},
		// The address has no default.
		RedisCache: Redis{PoolSize: 20, Timeout: 50 * time.Millisecond},

		RedisState: Redis{PoolSize: 10, Timeout: 500 * time.Millisecond},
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

	connString, _ := lookup("DATABASE_URL")
	if !namesTarget(connString) {
		invalid("DATABASE_URL", "is required and must be a PostgreSQL URL (postgres://) that names a host, user and database")
	}
	cfg.Database.URL = NewSecret(connString)

	if v, set := lookup("APP_URL"); set {
		cfg.AppURL = v
	}
	if appURL, ok := parseAppURL(cfg.AppURL); ok {
		cfg.AppURL = appURL
	} else {
		invalid("APP_URL", "must be an http or https URL with a host name and no path, such as http://app.localhost:8080")
	}
	if v, set := lookup("SMTP_ADDR"); set {
		if !isHostPort(v) {
			invalid("SMTP_ADDR", "must be host:port, with a port from 1 to 65535")
		}
		cfg.Mail.SMTPAddr = v
	}
	if v, set := lookup("MAIL_FROM"); set {
		if !isBareAddress(v) {
			invalid("MAIL_FROM", "must be an email address alone, such as no-reply@app.localhost")
		}
		cfg.Mail.From = v
	}

	cfg.Links = loadLinks(lookup, invalid)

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

	pool("DATABASE_EVENTS", &cfg.Database.Events)

	redis := func(prefix string, dst *Redis) {
		addr, _ := lookup(prefix + "_ADDR")
		if !isHostPort(addr) {
			invalid(prefix+"_ADDR", "is required and must be host:port, with a port from 1 to 65535")
		}
		dst.Addr = addr
		if v, set := lookup(prefix + "_POOL_SIZE"); set {
			n, err := strconv.ParseInt(v, 10, 32)
			if err != nil || n <= 0 {
				invalid(prefix+"_POOL_SIZE", "must be a positive integer")
			}
			dst.PoolSize = int(n)
		}
		if v, set := lookup(prefix + "_TIMEOUT"); set {
			d, err := time.ParseDuration(v)
			if err != nil || d < minRedisTimeout || d > maxRedisTimeout {
				invalid(prefix+"_TIMEOUT", "must be a duration from 1ms to 500ms, such as 50ms")
			}
			dst.Timeout = d
		}
	}
	redis("REDIS_CACHE", &cfg.RedisCache)

	cfg.Protection = loadProtection(lookup, invalid)

	cfg.JWTSecret = loadJWTSecret(lookup, invalid)

	redis("REDIS_STATE", &cfg.RedisState)
	cfg.Ingest = loadIngest(lookup, invalid)
	cfg.PartitionInterval = loadPartitionInterval(lookup, invalid)

	cfg.Consumer = loadConsumer(lookup, invalid)

	cfg.RateLimit = loadRateLimit(lookup, invalid)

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
