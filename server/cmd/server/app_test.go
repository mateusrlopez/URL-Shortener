package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
)

// waitLimit only stops a broken test from hanging. No test waits for it.
const waitLimit = 10 * time.Second

// downRedis is a Redis that nothing listens for. A client only connects when a
// command needs it, so most tests never notice.
const downRedis = "127.0.0.1:1"

const testJWTSecret = "a fictitious secret of at least 32 bytes"

func testRedis(addr string) config.Redis {
	return config.Redis{Addr: addr, PoolSize: 2, Timeout: 500 * time.Millisecond}
}

type running struct {
	app       *app
	publicURL string
	metricURL string
	client    *http.Client
	// stop starts the shutdown, as a signal would.
	stop context.CancelFunc
	// done receives the result of serve.
	done <-chan error
}

// start runs an instance on free ports. register adds routes before it serves.
func start(t *testing.T, shutdownTimeout time.Duration, register func(*app)) *running {
	t.Helper()
	return startWith(t, testDatabase(downDatabase), shutdownTimeout, register)
}

// emptyBlocklist is a valid blocklist file that blocks nothing.
func emptyBlocklist(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "blocklist.txt")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("write the blocklist: %v", err)
	}
	return path
}

func build(t *testing.T, cfg config.Config) *app {
	t.Helper()
	if cfg.Database == (config.Database{}) {
		cfg.Database = testDatabase(downDatabase)
	}
	if cfg.RedisCache == (config.Redis{}) {
		cfg.RedisCache = testRedis(downRedis)
	}
	if cfg.Protection == (config.Protection{}) {
		cfg.Protection = config.Protection{BreakerFailures: 10, BreakerPause: time.Second, ReadLimit: 100}
	}
	if cfg.Links.BlocklistFile == "" {
		cfg.Links.BlocklistFile = emptyBlocklist(t)
	}
	if cfg.Links.ShortURL == "" {
		cfg.Links.ShortURL = "http://s.localhost:8080"
	}
	if cfg.JWTSecret == (config.Secret{}) {
		cfg.JWTSecret = config.NewSecret(testJWTSecret)
	}
	if cfg.RedisState == (config.Redis{}) {
		cfg.RedisState = testRedis(downRedis)
	}
	if cfg.Ingest == (config.Ingest{}) {
		cfg.Ingest = config.Ingest{BufferSize: 100, BatchSize: 10, BatchWait: 10 * time.Millisecond, StreamCap: 1000}
	}
	if cfg.Consumer == (config.Consumer{}) {
		cfg.Consumer = config.Consumer{
			BatchSize: 100, BatchWait: 10 * time.Millisecond, ClaimAfter: 30 * time.Second, MaxDeliveries: 5,
		}
	}
	if cfg.PartitionInterval == 0 {
		cfg.PartitionInterval = time.Hour
	}
	if cfg.RateLimit == (config.RateLimit{}) {
		// A limit that only the tests of it reach.
		cfg.RateLimit = config.RateLimit{
			AuthRequests: 1000, AuthWindow: time.Minute,
			LinkRequests: 1000, LinkWindow: time.Minute,
			Timeout: 50 * time.Millisecond, PoolSize: 2, LocalCounters: 100,
		}
	}
	if cfg.AppURL == "" {
		cfg.AppURL = "http://app.localhost:8080"
	}
	a, err := newApp(t.Context(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("newApp: %v", err)
	}
	return a
}

// startWith is start with a database of the test.
func startWith(t *testing.T, database config.Database, shutdownTimeout time.Duration, register func(*app)) *running {
	t.Helper()
	return startConfig(t, config.Config{Database: database, ShutdownTimeout: shutdownTimeout}, register)
}

// startWithRedis is startWith with a Redis of the test too.
func startWithRedis(t *testing.T, database config.Database, redis config.Redis) *running {
	t.Helper()
	return startConfig(t, config.Config{Database: database, RedisCache: redis, ShutdownTimeout: waitLimit}, nil)
}

// startConfig runs an instance with cfg on free ports.
func startConfig(t *testing.T, cfg config.Config, register func(*app)) *running {
	t.Helper()
	cfg.HTTPAddr, cfg.MetricsAddr = "127.0.0.1:0", "127.0.0.1:0"
	a := build(t, cfg)
	if register != nil {
		register(a)
	}
	if err := a.listen(t.Context()); err != nil {
		t.Fatalf("listen: %v", err)
	}

	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		done <- a.serve(ctx)
		close(finished)
	}()

	transport := &http.Transport{}
	t.Cleanup(func() {
		stop()
		receive(t, finished)
		transport.CloseIdleConnections()
	})
	return &running{
		app:       a,
		publicURL: "http://" + a.publicListener.Addr().String(),
		metricURL: "http://" + a.internalListener.Addr().String(),
		client:    &http.Client{Transport: transport, Timeout: waitLimit},
		stop:      stop,
		done:      done,
	}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(waitLimit):
		t.Error("timed out waiting on a channel")
		var zero T
		return zero
	}
}

func get(t *testing.T, client *http.Client, url string) (int, string) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("close body: %v", err)
		}
	}()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	return resp.StatusCode, string(body)
}

func serveLocally(a *app, path string) int {
	rec := httptest.NewRecorder()
	a.public.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code
}

func TestHealthAndReadiness(t *testing.T) {
	s := start(t, waitLimit, nil)

	for _, path := range []string{"/healthz", "/readyz"} {
		if code, _ := get(t, s.client, s.publicURL+path); code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, code)
		}
	}
}

func TestNotReadyBeforeServing(t *testing.T) {
	a := build(t, config.Config{})

	if code := serveLocally(a, "/readyz"); code != http.StatusServiceUnavailable {
		t.Errorf("/readyz before serving = %d, want 503", code)
	}
	if code := serveLocally(a, "/healthz"); code != http.StatusOK {
		t.Errorf("/healthz before serving = %d, want 200", code)
	}
}

// AC-OPS-08: /metrics is on the internal port and absent from the public one.
func TestMetricsOnlyOnInternalPort(t *testing.T) {
	s := start(t, waitLimit, nil)
	get(t, s.client, s.publicURL+"/healthz")

	if code, _ := get(t, s.client, s.publicURL+"/metrics"); code != http.StatusNotFound {
		t.Errorf("public GET /metrics = %d, want 404", code)
	}
	for _, path := range []string{"/healthz", "/readyz"} {
		if code, _ := get(t, s.client, s.metricURL+path); code != http.StatusNotFound {
			t.Errorf("internal GET %s = %d, want 404", path, code)
		}
	}

	code, body := get(t, s.client, s.metricURL+"/metrics")
	if code != http.StatusOK {
		t.Fatalf("internal GET /metrics = %d, want 200", code)
	}
	for _, want := range []string{
		"go_goroutines ",
		`http_requests_total{code="200",method="GET",route="/healthz"} 1`,
		`http_requests_total{code="404",method="GET",route="unmatched"} 1`,
		`http_request_duration_seconds_count{method="GET",route="/healthz"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics is missing %q", want)
		}
	}
}

// AC-OPS-07 (first half): an in-flight request finishes during shutdown.
func TestShutdownFinishesInFlightRequests(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	shuttingDown := make(chan struct{})
	s := start(t, waitLimit, func(a *app) {
		a.mux.HandleFunc("GET /slow", func(w http.ResponseWriter, _ *http.Request) {
			close(entered)
			<-release
			_, _ = io.WriteString(w, "finished")
		})
		// Runs once the listeners are closed.
		a.public.RegisterOnShutdown(func() { close(shuttingDown) })
	})

	type result struct {
		code int
		body string
		err  error
	}
	response := make(chan result, 1)
	go func() {
		resp, err := s.client.Get(s.publicURL + "/slow")
		if err != nil {
			response <- result{err: err}
			return
		}
		body, err := io.ReadAll(resp.Body)
		response <- result{resp.StatusCode, string(body), errors.Join(err, resp.Body.Close())}
	}()
	receive(t, entered)

	s.stop()
	receive(t, shuttingDown)

	// The listener is closed, so no connection can ask for /readyz anymore.
	// The handler shows what the instance reports from here on.
	if code := serveLocally(s.app, "/readyz"); code != http.StatusServiceUnavailable {
		t.Errorf("/readyz during shutdown = %d, want 503", code)
	}
	if code := serveLocally(s.app, "/healthz"); code != http.StatusOK {
		t.Errorf("/healthz during shutdown = %d, want 200", code)
	}
	conn, err := net.DialTimeout("tcp", s.app.publicListener.Addr().String(), waitLimit)
	if err == nil {
		_ = conn.Close()
		t.Error("a new connection was accepted during shutdown")
	}
	if code, _ := get(t, s.client, s.metricURL+"/metrics"); code != http.StatusOK {
		t.Errorf("/metrics during shutdown = %d, want 200", code)
	}
	select {
	case err := <-s.done:
		t.Fatalf("serve returned with a request in flight: %v", err)
	default:
	}

	close(release)
	got := receive(t, response)
	if got.err != nil || got.code != http.StatusOK || got.body != "finished" {
		t.Errorf("in-flight request = %d %q, %v; want 200 %q", got.code, got.body, got.err, "finished")
	}
	if err := receive(t, s.done); err != nil {
		t.Errorf("serve = %v, want nil", err)
	}
}

// AC-OPS-07: the wait for in-flight requests is limited by the configuration.
func TestShutdownGivesUpAfterTimeout(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	s := start(t, time.Millisecond, func(a *app) {
		a.mux.HandleFunc("GET /stuck", func(http.ResponseWriter, *http.Request) {
			close(entered)
			<-release
		})
	})
	defer close(release)

	failed := make(chan error, 1)
	go func() {
		resp, err := s.client.Get(s.publicURL + "/stuck")
		if err == nil {
			err = resp.Body.Close()
		}
		failed <- err
	}()
	receive(t, entered)
	s.stop()

	err := receive(t, s.done)
	if err == nil {
		t.Error("serve = nil, want an error for the abandoned request")
	} else if strings.Contains(err.Error(), "database") {
		// The request used up the timeout, and it holds no connection.
		t.Errorf("serve = %v, blames the idle pools", err)
	}
	if err := receive(t, failed); err == nil {
		t.Error("the abandoned request got a response, want a closed connection")
	}
}

func TestRunRefusesInvalidConfiguration(t *testing.T) {
	// DATABASE_URL, REDIS_CACHE_ADDR and JWT_SECRET are missing, three of the five
	// problems.
	vars := map[string]string{"HTTP_ADDR": "secret-one", "SHUTDOWN_TIMEOUT": "secret-two"}
	var out bytes.Buffer

	code := run(t.Context(), func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}, &out)

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	var record struct {
		Level    string   `json:"level"`
		Problems []string `json:"problems"`
	}
	if err := json.Unmarshal(out.Bytes(), &record); err != nil {
		t.Fatalf("log is not one JSON record: %v: %s", err, &out)
	}
	if record.Level != "ERROR" || len(record.Problems) != 7 {
		t.Errorf("record = %+v, want an ERROR with 7 problems", record)
	}
	if strings.Contains(out.String(), "secret") {
		t.Errorf("log prints a value: %s", &out)
	}
}

func TestServeStopsWhenAListenerDies(t *testing.T) {
	listeners := map[string]func(*app) net.Listener{
		"public":   func(a *app) net.Listener { return a.publicListener },
		"internal": func(a *app) net.Listener { return a.internalListener },
	}
	for name, listener := range listeners {
		t.Run(name, func(t *testing.T) {
			s := start(t, waitLimit, nil)
			// Both servers are running.
			get(t, s.client, s.publicURL+"/healthz")
			get(t, s.client, s.metricURL+"/metrics")

			if err := listener(s.app).Close(); err != nil {
				t.Fatalf("close listener: %v", err)
			}

			if err := receive(t, s.done); !errors.Is(err, net.ErrClosed) {
				t.Errorf("serve = %v, want the listener's error", err)
			}
		})
	}
}

func TestListenReleasesPublicPortWhenMetricsPortFails(t *testing.T) {
	// A port that was just free, so that it can be checked afterwards.
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	publicAddr := probe.Addr().String()
	// Opened while probe still holds its port, so the two cannot be the same.
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy a port: %v", err)
	}
	defer func() { _ = busy.Close() }()
	if err := probe.Close(); err != nil {
		t.Fatalf("close probe: %v", err)
	}

	a := build(t, config.Config{
		HTTPAddr:    publicAddr,
		MetricsAddr: busy.Addr().String(),
	})
	if err := a.listen(t.Context()); err == nil {
		t.Fatal("listen with the metrics port in use succeeded")
	}

	again, err := net.Listen("tcp", publicAddr)
	if err != nil {
		t.Fatalf("the public port was not released: %v", err)
	}
	if err := again.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
}

func TestListenFailsOnPortInUse(t *testing.T) {
	s := start(t, waitLimit, nil)
	a := build(t, config.Config{
		HTTPAddr:    "127.0.0.1:0",
		MetricsAddr: s.app.internalListener.Addr().String(),
	})

	if err := a.listen(t.Context()); err == nil {
		t.Error("listen on a port in use succeeded")
	}
}
