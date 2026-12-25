// Package eventlist serves the individual visits of a link, newest first, in
// pages, with masked IPs. It reads the events of the metrics module.
package eventlist

import (
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/eventlist/internal/db"
)

// Module serves the list of visits.
type Module struct {
	queries *db.Queries
}

// Register adds the view to routes. pool is the management pool.
func Register(routes *metrics.Routes, pool *pgxpool.Pool) {
	m := &Module{queries: db.New(pool)}
	routes.Handle("events", m.list)
}

// list answers a page of the visits still stored (AC-DSH-04).
//
// The position of a page is the last visit of the one before, so visits that
// arrive meanwhile move no row from one page to another. A visit stored late
// comes in a later page if it is older than the position, and otherwise only
// when the list is read again from the start.
func (m *Module) list(w http.ResponseWriter, r *http.Request, link links.ID) error {
	before, size, ok := pageOf(r.URL.RawQuery)
	if !ok {
		return metrics.ErrInvalidRequest
	}
	// One visit more than the page tells whether another page follows, so that
	// the last one is not empty, unless a partition is removed between two pages.
	rows, err := m.queries.ListVisits(r.Context(), db.ListVisitsParams{
		LinkID:   pgtype.UUID{Bytes: link, Valid: true},
		BeforeAt: before.at,
		BeforeID: pgtype.UUID{Bytes: before.id, Valid: true},
		MaxRows:  size + 1,
	})
	if err != nil {
		return fmt.Errorf("list the visits: %w", err)
	}
	page := metrics.EventPage{}
	if len(rows) > int(size) {
		rows = rows[:size]
		last := rows[size-1]
		cursor := position{at: last.OccurredAt, id: last.ID.Bytes}.cursor()
		page.NextCursor = &cursor
	}
	// Never null, also without visits.
	page.Items = make([]metrics.Event, len(rows))
	for i, row := range rows {
		ip, err := maskedIP(row.MaskedNetwork)
		if err != nil {
			return err
		}
		page.Items[i] = metrics.Event{
			OccurredAt:      row.OccurredAt.UTC(),
			MaskedIp:        ip,
			ReferrerDomain:  row.ReferrerDomain,
			Browser:         row.Browser,
			OperatingSystem: row.Os,
			Device:          row.Device,
		}
	}
	metrics.WriteJSON(w, page)
	return nil
}
