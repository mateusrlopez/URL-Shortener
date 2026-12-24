package observability

import "github.com/prometheus/client_golang/prometheus"

// eventMetrics are those of the events of the redirect.
type eventMetrics struct {
	accepted  prometheus.Counter
	published prometheus.Counter
	drops     *prometheus.CounterVec
	pending   prometheus.Gauge
	stored    prometheus.Counter
	duplicate prometheus.Counter
}

// Where an event can be dropped, and why. Both sets are closed (AC-EVT-06).
const (
	dropBuffer   = "buffer"
	dropStream   = "stream"
	dropConsumer = "consumer"

	dropFull     = "full"
	dropClosed   = "closed"
	dropShutdown = "shutdown"
	dropFailed   = "failed"

	dropMalformed   = "malformed"
	dropNoPartition = "no_partition"
)

// drops is every location and reason there is, to show them at zero.
var drops = [][2]string{
	{dropBuffer, dropFull},
	{dropBuffer, dropClosed},
	{dropBuffer, dropShutdown},
	{dropStream, dropFull},
	{dropStream, dropFailed},
	{dropConsumer, dropMalformed},
	{dropConsumer, dropNoPartition},
	{dropConsumer, dropFailed},
}

func (m *Metrics) registerEvents() {
	m.events = eventMetrics{
		accepted: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "events_accepted_total",
			Help: "Events of redirects that got into the buffer.",
		}),
		published: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "events_published_total",
			Help: "Events added to the stream, by the answer of redis-state.",
		}),
		drops: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "events_dropped_total",
			Help: "Events that will not reach the database, by location and reason. In the buffer: " +
				"full, closed (recorded during the shutdown) and shutdown (not published within its limit). " +
				"In the stream: full (at its cap) and failed (the call failed or timed out, " +
				"and may still have been stored). In the consumer: malformed (not a readable event), " +
				"no_partition (of a day that will not get one) and failed (its storage failed too often " +
				"with the database available).",
		}, []string{"location", "reason"}),
		pending: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "events_pending",
			Help: "Events in the stream of redis-state, neither stored nor dropped yet. All instances show " +
				"the same stream, so do not add them up. While redis-state does not answer it keeps " +
				"the last value, and is 0 before the first answer.",
		}),
		stored: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "events_stored_total",
			Help: "Events that the consumer of this instance added to the database.",
		}),
		duplicate: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "events_duplicate_total",
			Help: "Deliveries of events that were already stored, which were not counted again.",
		}),
	}
	// Declared from the start, so that zero is visible.
	for _, drop := range drops {
		m.events.drops.WithLabelValues(drop[0], drop[1])
	}
	m.registry.MustRegister(m.events.accepted, m.events.published, m.events.drops, m.events.pending,
		m.events.stored, m.events.duplicate)
}

func (m *Metrics) dropped(location, reason string, n int) {
	m.events.drops.WithLabelValues(location, reason).Add(float64(n))
}

// EventAccepted counts an event that got into the buffer.
func (m *Metrics) EventAccepted() { m.events.accepted.Inc() }

// EventsDroppedBufferFull counts events that found the buffer full.
func (m *Metrics) EventsDroppedBufferFull(n int) { m.dropped(dropBuffer, dropFull, n) }

// EventsDroppedBufferClosed counts events that came during the shutdown.
func (m *Metrics) EventsDroppedBufferClosed(n int) { m.dropped(dropBuffer, dropClosed, n) }

// EventsDroppedBufferShutdown counts buffered events that the shutdown had no
// time to publish.
func (m *Metrics) EventsDroppedBufferShutdown(n int) { m.dropped(dropBuffer, dropShutdown, n) }

// EventsPublished counts events added to the stream.
func (m *Metrics) EventsPublished(n int) { m.events.published.Add(float64(n)) }

// EventsDroppedStreamFull counts events over the cap of the stream.
func (m *Metrics) EventsDroppedStreamFull(n int) { m.dropped(dropStream, dropFull, n) }

// EventsDroppedStreamFailed counts events of a publication that failed.
func (m *Metrics) EventsDroppedStreamFailed(n int) { m.dropped(dropStream, dropFailed, n) }

// EventsPending records the length of the stream.
func (m *Metrics) EventsPending(n int) { m.events.pending.Set(float64(n)) }

// EventsStored counts events added to the database.
func (m *Metrics) EventsStored(n int) { m.events.stored.Add(float64(n)) }

// EventsDuplicate counts deliveries of events that were already stored.
func (m *Metrics) EventsDuplicate(n int) { m.events.duplicate.Add(float64(n)) }

// EventsDroppedConsumerMalformed counts messages that are not events.
func (m *Metrics) EventsDroppedConsumerMalformed(n int) { m.dropped(dropConsumer, dropMalformed, n) }

// EventsDroppedConsumerNoPartition counts events of a day without a partition.
func (m *Metrics) EventsDroppedConsumerNoPartition(n int) {
	m.dropped(dropConsumer, dropNoPartition, n)
}

// EventsDroppedConsumerFailed counts events that failed too many deliveries.
func (m *Metrics) EventsDroppedConsumerFailed(n int) { m.dropped(dropConsumer, dropFailed, n) }
