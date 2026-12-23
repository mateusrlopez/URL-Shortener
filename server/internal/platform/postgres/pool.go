package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
)

// connectTimeout limits opening a connection, unless the connection string sets
// connect_timeout. pgx goes on opening one after its caller gave up, and would
// otherwise keep a slot of the pool for 2 minutes.
const connectTimeout = 5 * time.Second

// NewPool returns a pool with the size and the time limit of cfg. It does not
// connect: connections are opened when first needed, so a database that is down
// neither fails nor delays it.
func NewPool(ctx context.Context, url config.Secret, cfg config.Pool) (*pgxpool.Pool, error) {
	poolConfig, err := pgxpool.ParseConfig(url.Reveal())
	if err != nil {
		// err is dropped: it may quote the connection string.
		return nil, errors.New("the database connection string cannot be parsed")
	}
	poolConfig.MaxConns = cfg.MaxConns
	if poolConfig.ConnConfig.ConnectTimeout == 0 {
		poolConfig.ConnConfig.ConnectTimeout = connectTimeout
	}
	poolConfig.ConnConfig.RuntimeParams["statement_timeout"] = strconv.FormatInt(cfg.Timeout.Milliseconds(), 10)
	poolConfig.ConnConfig.Tracer = limiter{timeout: cfg.Timeout}

	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("create the database pool: %w", err)
	}
	return pool, nil
}

// Close closes the pools at the same time. Each one waits for its connections
// to be released, and Close gives up when ctx is done, leaving them to the end
// of the process.
func Close(ctx context.Context, pools ...*pgxpool.Pool) error {
	closed := make(chan struct{}, len(pools))
	for _, pool := range pools {
		go func() {
			pool.Close()
			closed <- struct{}{}
		}()
	}
	for range pools {
		select {
		case <-closed:
		case <-ctx.Done():
			return fmt.Errorf("database connections still in use: %w", ctx.Err())
		}
	}
	return nil
}
