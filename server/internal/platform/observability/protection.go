package observability

import "github.com/prometheus/client_golang/prometheus"

// protectionMetrics are those of the circuit breaker of redis-cache and of the
// limit of concurrent reads.
type protectionMetrics struct {
	breakerState       prometheus.Gauge
	breakerTransitions *prometheus.CounterVec
	cacheBypasses      prometheus.Counter
	readsRefused       prometheus.Counter
}

// The states of the breaker, as the gauge and the label give them.
const (
	breakerClosed   = "closed"
	breakerOpen     = "open"
	breakerHalfOpen = "half_open"
)

func (m *Metrics) registerProtection() {
	m.protection = protectionMetrics{
		breakerState: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "cache_circuit_breaker_state",
			Help: "State of the circuit breaker of the link cache: 0 closed (calls are made), " +
				"1 open (no calls), 2 half-open (one request is probing).",
		}),
		breakerTransitions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "cache_circuit_breaker_transitions_total",
			Help: "Changes of state of the circuit breaker of the link cache, by the state entered.",
		}, []string{"state"}),
		cacheBypasses: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cache_bypasses_total",
			Help: "Lookups not made because the circuit breaker did not let them through. Not in cache_lookups_total.",
		}),
		readsRefused: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "redirect_reads_refused_total",
			Help: "Database reads of redirects not made because the limit of concurrent reads was reached. " +
				"One read may have several requests waiting for it.",
		}),
	}
	// Declared from the start, so that zero is visible.
	for _, state := range []string{breakerClosed, breakerOpen, breakerHalfOpen} {
		m.protection.breakerTransitions.WithLabelValues(state)
	}
	m.registry.MustRegister(m.protection.breakerState, m.protection.breakerTransitions,
		m.protection.cacheBypasses, m.protection.readsRefused)
}

func (m *Metrics) breakerEntered(state string, value float64) {
	m.protection.breakerState.Set(value)
	m.protection.breakerTransitions.WithLabelValues(state).Inc()
}

// BreakerClosed records that the circuit breaker closed.
func (m *Metrics) BreakerClosed() { m.breakerEntered(breakerClosed, 0) }

// BreakerOpened records that the circuit breaker opened.
func (m *Metrics) BreakerOpened() { m.breakerEntered(breakerOpen, 1) }

// BreakerHalfOpened records that a request started to probe.
func (m *Metrics) BreakerHalfOpened() { m.breakerEntered(breakerHalfOpen, 2) }

// CacheBypassed counts a lookup that the circuit breaker did not let through.
func (m *Metrics) CacheBypassed() { m.protection.cacheBypasses.Inc() }

// ReadRefused counts a database read not made because of the limit.
func (m *Metrics) ReadRefused() { m.protection.readsRefused.Inc() }
