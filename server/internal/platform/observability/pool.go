package observability

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

// RegisterPool exposes the usage of a PostgreSQL pool, told apart from the
// others by the label pool. name must be unique in the registry. The statistics
// are read at each scrape, which never touches the database, and stay readable
// while the pool closes and after it.
func (m *Metrics) RegisterPool(name string, pool *pgxpool.Pool) {
	m.registry.MustRegister(newPoolCollector(name, pool))
}

type poolMetric struct {
	desc  *prometheus.Desc
	kind  prometheus.ValueType
	value func(*pgxpool.Stat) float64
}

type poolCollector struct {
	pool    *pgxpool.Pool
	metrics []poolMetric
}

func newPoolCollector(name string, pool *pgxpool.Pool) poolCollector {
	metric := func(metricName, help string, kind prometheus.ValueType, value func(*pgxpool.Stat) float64) poolMetric {
		desc := prometheus.NewDesc(metricName, help, nil, prometheus.Labels{"pool": name})
		return poolMetric{desc: desc, kind: kind, value: value}
	}
	gauge, counter := prometheus.GaugeValue, prometheus.CounterValue
	return poolCollector{pool: pool, metrics: []poolMetric{
		metric("db_pool_max_connections", "Most connections the pool may hold.", gauge,
			func(s *pgxpool.Stat) float64 { return float64(s.MaxConns()) }),
		metric("db_pool_in_use_connections", "Connections a caller holds now.", gauge,
			func(s *pgxpool.Stat) float64 { return float64(s.AcquiredConns()) }),
		metric("db_pool_idle_connections", "Open connections nobody holds now.", gauge,
			func(s *pgxpool.Stat) float64 { return float64(s.IdleConns()) }),
		metric("db_pool_connections", "Connections in the pool now: in use, idle and being opened.", gauge,
			func(s *pgxpool.Stat) float64 { return float64(s.TotalConns()) }),
		metric("db_pool_acquires_total", "Connections handed to a caller.", counter,
			func(s *pgxpool.Stat) float64 { return float64(s.AcquireCount()) }),
		metric("db_pool_waited_acquires_total",
			"Connections handed to a caller that had to wait, for one to be released or opened.", counter,
			func(s *pgxpool.Stat) float64 { return float64(s.EmptyAcquireCount()) }),
		metric("db_pool_canceled_acquires_total",
			"Acquisitions given up, by the time limit or the caller, while waiting for a connection or opening one.", counter,
			func(s *pgxpool.Stat) float64 { return float64(s.CanceledAcquireCount()) }),
		metric("db_pool_acquire_wait_seconds_total",
			"Time waited by the acquisitions of db_pool_waited_acquires_total. Those given up are not included.", counter,
			func(s *pgxpool.Stat) float64 { return s.EmptyAcquireWaitTime().Seconds() }),
	}}
}

func (c poolCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, m := range c.metrics {
		ch <- m.desc
	}
}

func (c poolCollector) Collect(ch chan<- prometheus.Metric) {
	stat := c.pool.Stat()
	for _, m := range c.metrics {
		ch <- prometheus.MustNewConstMetric(m.desc, m.kind, m.value(stat))
	}
}
