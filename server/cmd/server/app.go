package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/httpserver"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/observability"
)

// app is the wiring and lifecycle of one instance.
type app struct {
	cfg    config.Config
	logger *slog.Logger

	// mux holds the public routes.
	mux       *http.ServeMux
	readiness *httpserver.Readiness

	public   *http.Server
	internal *http.Server

	publicListener   net.Listener
	internalListener net.Listener
}

func newApp(cfg config.Config, logger *slog.Logger) *app {
	metrics := observability.NewMetrics()
	readiness := &httpserver.Readiness{}

	mux := http.NewServeMux()
	httpserver.RegisterHealth(mux, readiness)

	internalMux := http.NewServeMux()
	internalMux.Handle("GET /metrics", metrics.Handler())

	return &app{
		cfg:       cfg,
		logger:    logger,
		mux:       mux,
		readiness: readiness,
		public:    httpserver.New(httpserver.Instrument(mux, logger, metrics), logger),
		internal:  httpserver.New(internalMux, logger),
	}
}

// listen binds both ports, so that a port in use fails the startup.
func (a *app) listen(ctx context.Context) error {
	// A signal received during startup is handled by serve, not here.
	ctx = context.WithoutCancel(ctx)
	var lc net.ListenConfig

	public, err := lc.Listen(ctx, "tcp", a.cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on HTTP_ADDR: %w", err)
	}
	internal, err := lc.Listen(ctx, "tcp", a.cfg.MetricsAddr)
	if err != nil {
		return errors.Join(fmt.Errorf("listen on METRICS_ADDR: %w", err), public.Close())
	}
	a.publicListener, a.internalListener = public, internal
	return nil
}

// serve answers requests until ctx is done or a server fails, then shuts down.
// It must follow a successful listen.
func (a *app) serve(ctx context.Context) error {
	failed := make(chan error, 2)
	start := func(srv *http.Server, l net.Listener) {
		go func() {
			if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
				failed <- err
			}
		}()
	}

	a.readiness.Set(true)
	start(a.internal, a.internalListener)
	start(a.public, a.publicListener)
	a.logger.Info("server started",
		"http_addr", a.publicListener.Addr().String(),
		"metrics_addr", a.internalListener.Addr().String())

	var failure error
	select {
	case <-ctx.Done():
	case failure = <-failed:
	}
	return errors.Join(failure, a.shutdown(context.WithoutCancel(ctx)))
}

// shutdown runs the steps in order. Each one starts after the previous ends.
func (a *app) shutdown(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, a.cfg.ShutdownTimeout)
	defer cancel()
	a.logger.Info("shutting down")

	// 1. Stop reporting ready.
	a.readiness.Set(false)

	// 2. Refuse new connections and let in-flight requests finish.
	publicErr := a.public.Shutdown(ctx)
	if publicErr != nil {
		publicErr = errors.Join(fmt.Errorf("requests still running after %s: %w", a.cfg.ShutdownTimeout, publicErr),
			a.public.Close())
	}

	// Work that depends on requests being over, such as publishing buffered
	// events, goes here.

	// 3. Close the internal server last, so that metrics stay readable while
	// requests drain. Nothing on it is worth waiting for.
	internalErr := a.internal.Close()

	if err := errors.Join(publicErr, internalErr); err != nil {
		return err
	}
	a.logger.Info("shutdown complete")
	return nil
}
