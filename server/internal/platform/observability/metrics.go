package observability

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics is the registry of one instance.
type Metrics struct {
	registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec

	cacheLookups       *prometheus.CounterVec
	cacheWriteFailures prometheus.Counter

	protection protectionMetrics

	events eventMetrics
}

// NewMetrics returns a registry with the runtime and HTTP metrics.
func NewMetrics() *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Requests handled by the public server.",
		}, []string{"route", "method", "code"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "http_request_duration_seconds",
			Help: "Time the public server took to handle a request.",
			// Fine below 20 ms, the redirect's p99 target.
			Buckets: []float64{.0005, .001, .0025, .005, .01, .015, .02, .03, .05, .1, .25, .5, 1, 2.5, 5},
		}, []string{"route", "method"}),
		cacheLookups: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "cache_lookups_total",
			Help: "Lookups in the link cache, by result: hit, miss or error.",
		}, []string{"result"}),
		cacheWriteFailures: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cache_write_failures_total",
			Help: "Writes to the link cache that failed.",
		}),
	}
	// Declared from the start, so that zero is visible.
	for _, result := range []string{cacheHit, cacheMiss, cacheError} {
		m.cacheLookups.WithLabelValues(result)
	}
	m.registry.MustRegister(
		m.cacheLookups,
		m.cacheWriteFailures,
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.requests,
		m.duration,
	)
	m.registerProtection()
	m.registerEvents()
	return m
}

// ObserveRequest records one request. Every label must come from a bounded
// set: route is the matched pattern, never the request path.
func (m *Metrics) ObserveRequest(route, method string, code int, elapsed time.Duration) {
	m.requests.WithLabelValues(route, method, strconv.Itoa(code)).Inc()
	m.duration.WithLabelValues(route, method).Observe(elapsed.Seconds())
}

// The results of a cache lookup.
const (
	cacheHit   = "hit"
	cacheMiss  = "miss"
	cacheError = "error"
)

// CacheHit counts a lookup answered by the cache.
func (m *Metrics) CacheHit() { m.cacheLookups.WithLabelValues(cacheHit).Inc() }

// CacheMiss counts a lookup that found no usable entry.
func (m *Metrics) CacheMiss() { m.cacheLookups.WithLabelValues(cacheMiss).Inc() }

// CacheError counts a lookup that the cache failed to answer.
func (m *Metrics) CacheError() { m.cacheLookups.WithLabelValues(cacheError).Inc() }

// CacheWriteFailed counts an entry that could not be written.
func (m *Metrics) CacheWriteFailed() { m.cacheWriteFailures.Inc() }

// Handler serves the metrics in the Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}
