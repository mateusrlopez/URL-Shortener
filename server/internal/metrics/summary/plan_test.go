package summary

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// recorder keeps the last statement on the events that a pool ran.
type recorder struct {
	mu   sync.Mutex
	sql  string
	args []any
}

func (r *recorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "FROM access_events") {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.sql, r.args = data.SQL, data.Args
	}
	return ctx
}

func (*recorder) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// AC-DSH-02, AC-DSH-06: the series reads the partitions of the window only,
// through the index of link and time, even with older partitions left.
func TestSeriesPlan(t *testing.T) {
	t.Parallel()
	base := newFixture(t)
	now := utc("2026-12-25T13:30:00Z")
	id := base.link(t, owner, "Planned")
	base.visit(t, id, now.AddDate(0, 0, -45), now.AddDate(0, 0, -30), now.AddDate(0, 0, -29), now)

	config, err := pgxpool.ParseConfig(base.db.DSN)
	if err != nil {
		t.Fatal(err)
	}
	seen := &recorder{}
	config.ConnConfig.Tracer = seen
	// A table of a few rows is cheaper to scan whole: ask what the index gives.
	config.ConnConfig.RuntimeParams["enable_seqscan"] = "off"
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	f := serve(t, base.db, pool)
	f.module.now = func() time.Time { return now }

	for _, interval := range []string{"hour", "day"} {
		if got := total(f.seriesOf(t, owner, id, interval)); got != 2 {
			t.Errorf("by %s = %d visits, want 2", interval, got)
		}
		rows, err := pool.Query(t.Context(), "EXPLAIN (ANALYZE, COSTS OFF) "+seen.sql, seen.args...)
		if err != nil {
			t.Fatal(err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		plan := strings.Join(lines, "\n")
		// The index of each partition is named after it and its two columns.
		if !strings.Contains(plan, "_link_id_occurred_at_idx") || strings.Contains(plan, "Seq Scan") {
			t.Errorf("by %s does not use the index of link and time:\n%s", interval, plan)
		}
		for _, outside := range []string{"access_events_20261110", "access_events_20261125"} {
			if strings.Contains(plan, outside) {
				t.Errorf("by %s reads %s, before the window:\n%s", interval, outside, plan)
			}
		}
		if !strings.Contains(plan, "access_events_20261126") || !strings.Contains(plan, "access_events_20261225") {
			t.Errorf("by %s does not read the ends of the window:\n%s", interval, plan)
		}
	}
}
