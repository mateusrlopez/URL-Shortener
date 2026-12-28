package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/identity"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	dashboard "github.com/mateusrlopez/URL-Shortener/server/internal/metrics"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/breakdown"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/consume"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/eventlist"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/ingest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/retention"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/summary"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/httpserver"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/observability"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/postgres"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/ratelimit"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/redis"
	"github.com/mateusrlopez/URL-Shortener/server/internal/redirect"
)

// app is the wiring and lifecycle of one instance.
type app struct {
	cfg    config.Config
	logger *slog.Logger

	// mux holds the public routes.
	mux       *http.ServeMux
	readiness *httpserver.Readiness

	// The connection pools, closed on shutdown.
	redirectDB   *pgxpool.Pool
	managementDB *pgxpool.Pool

	// eventsDB is the pool of the event storage, closed on shutdown. The
	// partitions of events are created and removed in the background while the
	// instance serves, until stopPartitions.
	eventsDB       *pgxpool.Pool
	events         *store.Store
	stopPartitions func()

	// redisCache is the client of redis-cache, closed on shutdown.
	redisCache *goredis.Client

	// redisState is the client of redis-state, closed on shutdown after
	// publisher, which publishes the events of the redirects to it.
	redisState *goredis.Client
	publisher  *ingest.Publisher

	// accounts is the identity module, which sends email in the background.
	accounts *identity.Module

	// startConsumer starts the consumer of the events, which stores them until
	// the returned stop. Tests replace it.
	startConsumer func(context.Context) (stop func(context.Context))
	stopConsumer  func(context.Context)

	// redisLimits is the client of redis-state that only the rate limiter uses,
	// closed on shutdown.
	redisLimits *goredis.Client

	public   *http.Server
	internal *http.Server

	publicListener   net.Listener
	internalListener net.Listener
}

// accountsForModules is the identity module as the links and the metrics modules
// ask for it.
type accountsForModules struct{ *identity.Module }

func (accountsForModules) AccountID(ctx context.Context) (pgtype.UUID, bool) {
	return identity.AccountID(ctx)
}

func newApp(ctx context.Context, cfg config.Config, logger *slog.Logger) (*app, error) {
	// Read before anything starts: a missing or invalid file stops here.
	blocklist, err := links.LoadBlocklist(cfg.Links.BlocklistFile)
	if err != nil {
		return nil, err
	}
	// An empty file is valid, so the number shows one that was emptied. Never
	// the domains.
	logger.Info("blocklist loaded", "domains", blocklist.Len())

	// Creating a pool does not connect, so a database that is down does not
	// stop the instance.
	redirectDB, err := postgres.NewPool(ctx, cfg.Database.URL, cfg.Database.Redirect)
	if err != nil {
		return nil, fmt.Errorf("redirect pool: %w", err)
	}
	managementDB, err := postgres.NewPool(ctx, cfg.Database.URL, cfg.Database.Management)
	if err != nil {
		redirectDB.Close()
		return nil, fmt.Errorf("management pool: %w", err)
	}

	eventsDB, err := postgres.NewPool(ctx, cfg.Database.URL, cfg.Database.Events)
	if err != nil {
		redirectDB.Close()
		managementDB.Close()
		return nil, fmt.Errorf("events pool: %w", err)
	}

	metrics := observability.NewMetrics()
	metrics.RegisterPool("redirect", redirectDB)
	metrics.RegisterPool("management", managementDB)
	metrics.RegisterPool("events", eventsDB)
	readiness := &httpserver.Readiness{}

	mux := http.NewServeMux()
	httpserver.RegisterHealth(mux, readiness)

	// A pool of its own, so that the limiter never takes the connections of the
	// event publisher.
	redisLimits := redis.NewClient(config.Redis{
		Addr: cfg.RedisState.Addr, PoolSize: cfg.RateLimit.PoolSize, Timeout: cfg.RateLimit.Timeout,
	})
	limiter := ratelimit.New(redisLimits, cfg.RateLimit.Timeout, cfg.RateLimit.LocalCounters, logger)
	authLimit := limiter.With(ratelimit.Rule{Limit: cfg.RateLimit.AuthRequests, Window: cfg.RateLimit.AuthWindow})

	linkLimit := limiter.With(ratelimit.Rule{Limit: cfg.RateLimit.LinkRequests, Window: cfg.RateLimit.LinkWindow})

	// Each module registers its routes here, in one line, with the pool it
	// uses: redirectDB or managementDB.
	accounts := identity.Register(ctx, mux, managementDB, logger, cfg.AppURL, cfg.Mail, cfg.JWTSecret, authLimit)
	if _, err := links.Register(mux, managementDB, logger, accountsForModules{accounts}, linkLimit, links.Settings{
		AppURL: cfg.AppURL, ShortURL: cfg.Links.ShortURL, Blocklist: blocklist,
	}); err != nil {
		return nil, fmt.Errorf("links: %w", err)
	}
	// The dashboard reads through the management pool, the owner check included.
	routes, err := dashboard.NewRoutes(mux, cfg.AppURL, logger, accountsForModules{accounts}, links.NewStore(managementDB))
	if err != nil {
		return nil, fmt.Errorf("dashboard: %w", err)
	}
	summary.Register(routes, managementDB)
	breakdown.Register(routes, managementDB)
	eventlist.Register(routes, managementDB)
	redisCache := redis.NewClient(cfg.RedisCache)
	cache := redirect.NewCache(links.NewStore(redirectDB), redisCache, cfg.RedisCache.Timeout, metrics,
		cfg.Protection, logger)
	redisState := redis.NewClient(cfg.RedisState)
	publisher := ingest.New(ctx, redisState, cfg.RedisState.Timeout, cfg.Ingest, metrics, logger)
	redirect.New(cache, publisher, logger, time.Now).Register(mux)
	events := store.New(eventsDB)

	startConsumer := func(ctx context.Context) func(context.Context) {
		return consume.Start(ctx, cfg.RedisState, cfg.Consumer, events, metrics, logger).Close
	}

	internalMux := http.NewServeMux()
	internalMux.Handle("GET /metrics", metrics.Handler())

	return &app{
		cfg:          cfg,
		logger:       logger,
		mux:          mux,
		readiness:    readiness,
		redirectDB:   redirectDB,
		managementDB: managementDB,
		redisCache:   redisCache,
		accounts:     accounts,
		// Requests from another origin are refused before any route.
		public: httpserver.New(httpserver.Instrument(
			redirect.NotFoundPage(mux, identity.RefuseOtherOrigins(mux)), logger, metrics), logger),
		internal: httpserver.New(internalMux, logger),

		eventsDB: eventsDB,
		events:   events,

		redisState: redisState,
		publisher:  publisher,

		redisLimits: redisLimits,

		// Replaced by serve, which starts what it stops.
		stopPartitions: func() {},

		startConsumer: startConsumer,
		stopConsumer:  func(context.Context) {},
	}, nil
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

	// Does not wait for the database, which may be down.
	a.stopPartitions = retention.Start(ctx, a.events, a.cfg.PartitionInterval, a.logger)
	a.stopConsumer = a.startConsumer(ctx)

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
	// events, goes here, before the database is closed.
	// The publisher and the accounts close at the same time, under the same
	// limit, so that a redis-state that does not answer does not hold back the
	// close of the accounts. (Their senders go on by themselves meanwhile.)
	// Both end before the Redis clients and the pools close.
	var flushing sync.WaitGroup
	flushing.Go(func() { a.publisher.Close(ctx) })
	a.accounts.Close(ctx)
	flushing.Wait()
	// After the publisher, so that what it just published can still be stored.
	// What is left is taken over by another instance.
	a.stopConsumer(ctx)
	a.stopPartitions()

	// 3. Close the Redis client and the database pools, which no request uses
	// anymore. A read that every request abandoned ends by its own limit, and
	// a connection that is not released is waited for only until the limit of
	// step 2.
	redisErr := errors.Join(a.redisCache.Close(), a.redisState.Close(), a.redisLimits.Close())
	databaseErr := postgres.Close(ctx, a.redirectDB, a.managementDB, a.eventsDB)

	// 4. Close the internal server last, so that metrics stay readable while
	// requests drain. Nothing on it is worth waiting for.
	internalErr := a.internal.Close()

	if err := errors.Join(publicErr, redisErr, databaseErr, internalErr); err != nil {
		return err
	}
	a.logger.Info("shutdown complete")
	return nil
}
