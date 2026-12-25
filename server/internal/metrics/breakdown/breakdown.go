// Package breakdown serves the rankings of referrer domains, browsers,
// operating systems and devices of a link over the last 30 days. It reads the
// tables of the metrics module.
package breakdown

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/breakdown/internal/db"
)

// Module serves the rankings.
type Module struct {
	queries *db.Queries
	// now is the clock of the window. Tests replace it before any request.
	now func() time.Time
}

// Register adds the view to routes. pool is the management pool.
func Register(routes *metrics.Routes, pool *pgxpool.Pool) *Module {
	m := &Module{queries: db.New(pool), now: time.Now}
	routes.Handle("rankings", m.rankings)
	return m
}

// rankings answers the four top 10 of the last 30 days (AC-DSH-03).
func (m *Module) rankings(w http.ResponseWriter, r *http.Request, link links.ID) error {
	answer, err := m.rank(r.Context(), link, m.now())
	if err != nil {
		return err
	}
	metrics.WriteJSON(w, answer)
	return nil
}

// rank counts the visits of link by each value, in the window that now decides,
// which is that of the series: from metrics.WindowStart to the end of the hour
// of now. The order of each ranking is that of the statement.
func (m *Module) rank(ctx context.Context, link links.ID, now time.Time) (metrics.Rankings, error) {
	rows, err := m.queries.RankVisits(ctx, db.RankVisitsParams{
		LinkID: pgtype.UUID{Bytes: link, Valid: true},
		Since:  metrics.WindowStart(now),
		// Truncate counts from the zero time in UTC, so this is an hour of UTC.
		Before: now.UTC().Truncate(time.Hour).Add(time.Hour),
	})
	if err != nil {
		return metrics.Rankings{}, fmt.Errorf("rank the visits: %w", err)
	}

	// An empty ranking is an empty array, never null.
	answer := metrics.Rankings{
		ReferrerDomains:  []metrics.RankingEntry{},
		Browsers:         []metrics.RankingEntry{},
		OperatingSystems: []metrics.RankingEntry{},
		Devices:          []metrics.RankingEntry{},
	}
	// In the order of the dimensions of the statement.
	rankings := [...]*[]metrics.RankingEntry{
		&answer.ReferrerDomains, &answer.Browsers, &answer.OperatingSystems, &answer.Devices,
	}
	for _, row := range rows {
		entry := metrics.RankingEntry{Visits: row.Visits}
		// An empty name stands for the visits without a value.
		if row.Name != "" {
			entry.Name = &row.Name
		}
		ranking := rankings[row.Dimension]
		*ranking = append(*ranking, entry)
	}
	return answer, nil
}
