// Command server runs one instance of the URL shortener.
package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/observability"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// After the first signal, restore the default behavior, so that a second
	// one kills a shutdown that is taking too long.
	context.AfterFunc(ctx, stop)
	code := run(ctx, os.LookupEnv, os.Stdout)
	stop()
	os.Exit(code)
}

// run serves until ctx is done and returns the exit code.
func run(ctx context.Context, lookup func(string) (string, bool), out io.Writer) int {
	cfg, err := config.Load(lookup)
	if err != nil {
		logger := observability.NewLogger(out, slog.LevelInfo)
		var invalid *config.Error
		if errors.As(err, &invalid) {
			logger.Error("invalid configuration", "problems", invalid.Problems)
		} else {
			logger.Error("invalid configuration", "error", err)
		}
		return 1
	}

	logger := observability.NewLogger(out, cfg.LogLevel)
	a, err := newApp(ctx, cfg, logger)
	if err != nil {
		logger.Error("startup failed", "error", err)
		return 1
	}
	if err := a.listen(ctx); err != nil {
		logger.Error("startup failed", "error", err)
		return 1
	}
	if err := a.serve(ctx); err != nil {
		logger.Error("server failed", "error", err)
		return 1
	}
	return 0
}
