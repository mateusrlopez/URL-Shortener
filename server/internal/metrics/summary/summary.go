// Package summary serves the totals of a link and its visits over the last 30
// days, by hour or by day. It reads the tables of the metrics module.
package summary

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/summary/internal/db"
)

// windowDays is how many calendar days in UTC the series covers, today
// included.
const windowDays = 30

// Module serves the summary and the time series.
type Module struct {
	queries *db.Queries
	// now is the clock of the window of the series. Tests replace it before any
	// request.
	now func() time.Time
}

// Register adds both views to routes. pool is the management pool.
func Register(routes *metrics.Routes, pool *pgxpool.Pool) *Module {
	m := &Module{queries: db.New(pool), now: time.Now}
	routes.Handle("summary", m.summary)
	routes.Handle("timeseries", m.timeSeries)
	return m
}

// summary answers the visits since creation (AC-DSH-01). They come from the
// totals, never from the events, which are removed after 30 days.
func (m *Module) summary(w http.ResponseWriter, r *http.Request, link links.ID) error {
	answer := metrics.MetricsSummary{}
	totals, err := m.queries.GetTotals(r.Context(), pgtype.UUID{Bytes: link, Valid: true})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return fmt.Errorf("read the totals: %w", err)
	default:
		at := totals.LastVisitAt.UTC()
		answer.TotalVisits, answer.LastVisitAt = totals.Total, &at
	}
	metrics.WriteJSON(w, answer)
	return nil
}

// timeSeries answers the visits of the last 30 days (AC-DSH-02).
func (m *Module) timeSeries(w http.ResponseWriter, r *http.Request, link links.ID) error {
	interval, ok := intervalOf(r.URL.RawQuery)
	if !ok {
		return metrics.ErrInvalidRequest
	}
	points, err := m.series(r.Context(), link, interval, m.now())
	if err != nil {
		return err
	}
	metrics.WriteJSON(w, metrics.TimeSeries{Interval: interval, Points: points})
	return nil
}

// intervalOf reads the interval, which is required and given once.
func intervalOf(rawQuery string) (metrics.TimeSeriesInterval, bool) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil || len(query["interval"]) != 1 {
		return "", false
	}
	interval := metrics.TimeSeriesInterval(query["interval"][0])
	return interval, interval.Valid()
}

// series counts the visits of link by interval, in the window that now decides,
// oldest first, with the empty periods as zero.
//
// The window starts at 00:00 UTC, 29 days before the day of now, and ends with
// the hour of now, for both intervals, so that their sums agree. An event that
// the clock of another instance put slightly after now counts if it is within
// that hour, and is left out after it.
func (m *Module) series(ctx context.Context, link links.ID, interval metrics.TimeSeriesInterval,
	now time.Time,
) ([]metrics.TimeSeriesPoint, error) {
	// Truncate counts from the zero time in UTC, so these are whole hours and
	// days of UTC, in which every day has 24 hours.
	hour := now.UTC().Truncate(time.Hour)
	since := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, 1-windowDays)
	before := hour.Add(time.Hour)
	step := time.Hour
	if interval == metrics.TimeSeriesIntervalDay {
		step = 24 * time.Hour
	}

	rows, err := m.queries.CountVisits(ctx, db.CountVisitsParams{
		Unit:   string(interval),
		LinkID: pgtype.UUID{Bytes: link, Valid: true},
		Since:  since,
		Before: before,
	})
	if err != nil {
		return nil, fmt.Errorf("count the visits: %w", err)
	}
	visits := make(map[time.Time]int64, len(rows))
	for _, row := range rows {
		visits[row.Start.UTC()] = row.Visits
	}

	points := make([]metrics.TimeSeriesPoint, 0, before.Sub(since)/step+1)
	for start := since; start.Before(before); start = start.Add(step) {
		points = append(points, metrics.TimeSeriesPoint{Start: start, Visits: visits[start]})
	}
	return points, nil
}
