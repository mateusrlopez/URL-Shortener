package breakdown

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// recorder keeps the statements on the events that a pool ran.
type recorder struct {
	mu   sync.Mutex
	sql  []string
	args []any
}

func (r *recorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "FROM access_events") {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.sql, r.args = append(r.sql, data.SQL), data.Args
	}
	return ctx
}

func (*recorder) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// AC-DSH-03, AC-DSH-06: one statement gives the four rankings. It reads the
// partitions of the window only, through the index of link and time, and each
// of them once, even with older partitions left.
func TestRankingsPlan(t *testing.T) {
	t.Parallel()
	base := newFixture(t)
	id := base.link(t, owner, "Planned")
	for _, days := range []int{-45, -30, -29, 0} {
		base.visit(t, id, now.AddDate(0, 0, days), 1, all(ptr("x")))
	}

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

	f.rankingsOf(t, owner, id)
	if len(seen.sql) != 1 {
		t.Fatalf("%d statements on the events, want 1", len(seen.sql))
	}
	rows, err := pool.Query(t.Context(), "EXPLAIN (ANALYZE, COSTS OFF) "+seen.sql[0], seen.args...)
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
		t.Errorf("the index of link and time is not used:\n%s", plan)
	}
	for _, outside := range []string{"access_events_20261110", "access_events_20261125"} {
		if strings.Contains(plan, outside) {
			t.Errorf("%s is read, before the window:\n%s", outside, plan)
		}
	}
	for _, inside := range []string{"on access_events_20261126", "on access_events_20261225"} {
		if got := strings.Count(plan, inside); got != 1 {
			t.Errorf("%q is in the plan %d times, want 1:\n%s", inside, got, plan)
		}
	}
}
