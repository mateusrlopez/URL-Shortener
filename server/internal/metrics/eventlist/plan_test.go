package eventlist

import (
	"context"
	"encoding/json"
	"fmt"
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

// node is a node of a plan of EXPLAIN.
type node struct {
	Type     string  `json:"Node Type"`
	Relation string  `json:"Relation Name"`
	Index    string  `json:"Index Name"`
	Rows     float64 `json:"Actual Rows"`
	Loops    float64 `json:"Actual Loops"`
	Removed  float64 `json:"Rows Removed by Filter"`
	Plans    []node  `json:"Plans"`
}

// scans are the nodes that read a table and ran.
func (n node) scans() (out []node) {
	if n.Relation != "" && n.Loops > 0 {
		out = append(out, n)
	}
	for _, child := range n.Plans {
		out = append(out, child.scans()...)
	}
	return out
}

// AC-DSH-04, AC-DSH-06: the first page and a later one read about the rows they
// return, and one of each day, in the custom and in the generic plan, also of a link with few visits
// in a day that another link fills, which the primary key, of time and ID, would
// read whole. A later page reads no partition after its position.
func TestPagePlans(t *testing.T) {
	t.Parallel()
	base := newFixture(t)
	day := utc("2026-12-20T00:00:00Z")
	busy := base.link(t, owner, "Busy001")
	quiet := base.link(t, owner, "Quiet01")
	for i := range 4 {
		at := day.AddDate(0, 0, -i)
		base.visit(t, busy, fmt.Sprintf("seed%d", i), at.Add(time.Hour))
		// Many visits of the busy link over the day, without one call each.
		if _, err := base.db.Pool.Exec(t.Context(), `
			INSERT INTO access_events (occurred_at, id, link_id, referrer, user_agent)
			SELECT $1::timestamptz + n * interval '4 seconds', uuidv7(), $2::uuid, '', ''
			FROM generate_series(1, 20000) AS n`, at, busy); err != nil {
			t.Fatal(err)
		}
		base.visit(t, quiet, fmt.Sprintf("quiet%d", i), at.Add(2*time.Hour), at.Add(20*time.Hour))
	}
	if _, err := base.db.Pool.Exec(t.Context(), "ANALYZE access_events"); err != nil {
		t.Fatal(err)
	}

	config, err := pgxpool.ParseConfig(base.db.DSN)
	if err != nil {
		t.Fatal(err)
	}
	seen := &recorder{}
	config.ConnConfig.Tracer = seen
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	f := serve(t, base.db, pool)

	const limit = 3
	for name, id := range map[string]string{"busy": busy, "quiet": quiet} {
		first := f.page(t, owner, id, fmt.Sprintf("?limit=%d", limit))
		check := func(page string, newest time.Time) {
			t.Helper()
			for mode, plan := range plansOf(t, pool, seen) {
				read := 0.0
				for _, scan := range plan.scans() {
					read += (scan.Rows + scan.Removed) * scan.Loops
					if scan.Type != "Index Scan" {
						t.Errorf("%s %s page, %s: %s on %s", name, page, mode, scan.Type, scan.Relation)
					}
					if page == "later" && scan.Relation > "access_events_"+newest.Format("20060102") {
						t.Errorf("%s %s page, %s: visits %s", name, page, mode, scan.Relation)
					}
				}
				// The rows of the page, the one that tells whether another
				// follows, one that closes a group of equal times, the one at
				// the position itself, and the next one of each day merged.
				if read > float64(limit+3+len(plan.scans())) {
					t.Errorf("%s %s page, %s: reads %.0f rows", name, page, mode, read)
				}
			}
		}
		check("first", time.Time{})
		second := f.page(t, owner, id, fmt.Sprintf("?limit=%d&cursor=%s", limit, *first.NextCursor))
		if len(second.Items) != limit {
			t.Fatalf("%s: second page of %d", name, len(second.Items))
		}
		check("later", first.Items[limit-1].OccurredAt)
	}
}

// plansOf runs the last recorded statement again with each kind of plan.
func plansOf(t *testing.T, pool *pgxpool.Pool, seen *recorder) map[string]node {
	t.Helper()
	conn, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	seen.mu.Lock()
	statement, args := seen.sql, seen.args
	seen.mu.Unlock()

	literals := make([]string, len(args))
	for i, arg := range args {
		if at, ok := arg.(time.Time); ok {
			arg = at.Format(time.RFC3339Nano)
		}
		if err := conn.QueryRow(t.Context(), "SELECT quote_literal($1)", fmt.Sprint(literal(arg))).
			Scan(&literals[i]); err != nil {
			t.Fatal(err)
		}
	}
	run := func(sql string) {
		if _, err := conn.Exec(t.Context(), sql, pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Fatal(err)
		}
	}
	run("PREPARE planned AS " + statement)
	defer run("DEALLOCATE planned")

	plans := map[string]node{}
	for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
		run("SET plan_cache_mode = " + mode)
		var text []byte
		err := conn.QueryRow(t.Context(), "EXPLAIN (ANALYZE, COSTS OFF, FORMAT JSON) EXECUTE planned("+
			strings.Join(literals, ", ")+")", pgx.QueryExecModeSimpleProtocol).Scan(&text)
		if err != nil {
			t.Fatal(err)
		}
		var out []struct{ Plan node }
		if err := json.Unmarshal(text, &out); err != nil {
			t.Fatal(err)
		}
		plans[mode] = out[0].Plan
	}
	run("RESET plan_cache_mode")
	return plans
}

// literal is the text of an argument of the list.
func literal(arg any) any {
	if v, ok := arg.(interface{ String() string }); ok {
		return v.String()
	}
	return arg
}
