// Package redis creates the clients of the Redis servers. It holds what every
// Redis of the system shares, and no business rule: what is stored belongs to
// the module that stores it.
//
// # Time limits
//
// A module bounds each call with a context: the client obeys its deadline,
// also while waiting for a connection, and tries a command only once. The
// configured limit is the default for every socket operation.
//
// # Logs
//
// go-redis has one logger for the whole process, which writes to standard error
// outside the server's JSON log, and can write one line for each failed dial.
// It is turned off: callers count their failures in metrics instead.
package redis

import (
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/logging"
	"github.com/redis/go-redis/v9/maintnotifications"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
)

// dialTimeout limits opening a connection, which goes on after the caller that
// asked for it gave up. No caller waits longer than its own context.
const dialTimeout = time.Second

// NewClient returns a client with the settings of cfg. It does not connect:
// connections are opened when first needed, so a Redis that is down neither
// fails nor delays it.
func NewClient(cfg config.Redis) *goredis.Client {
	logging.Disable()
	return goredis.NewClient(&goredis.Options{
		Addr:     cfg.Addr,
		PoolSize: cfg.PoolSize,
		// No hidden retry: a command takes one limit, and a failed one is
		// seen by the caller.
		MaxRetries:    -1,
		DialerRetries: 1,
		// Without it go-redis ignores the deadline of the context.
		ContextTimeoutEnabled: true,
		DialTimeout:           dialTimeout,
		ReadTimeout:           cfg.Timeout,
		WriteTimeout:          cfg.Timeout,
		PoolTimeout:           cfg.Timeout,
		// No pipeline is used, so no second pool is kept for them.
		PipelinePoolSize: -1,
		// Features of managed Redis, which would add commands to each
		// connection.
		MaintNotificationsConfig: &maintnotifications.Config{Mode: maintnotifications.ModeDisabled},
		DisableIdentity:          true,
	})
}
