package links_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib" // the "pgx" driver for database/sql
	"github.com/pressly/goose/v3"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// recorded keeps the statement of the list as the module sends it.
type recorded struct {
	mu   sync.Mutex
	sql  string
	args []any
}

func (r *recorded) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.HasPrefix(q.SQL, "-- name: ListLinks ") {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.sql, r.args = q.SQL, q.Args
	}
	return ctx
}

func (*recorded) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

type planNode struct {
	Type      string     `json:"Node Type"`
	Index     string     `json:"Index Name"`
	Direction string     `json:"Scan Direction"`
	Condition string     `json:"Index Cond"`
	Rows      float64    `json:"Actual Rows"`
	Filtered  float64    `json:"Rows Removed by Filter"`
	Hit       int        `json:"Shared Hit Blocks"`
	Read      int        `json:"Shared Read Blocks"`
	Plans     []planNode `json:"Plans"`
}

// AC-LNK-11: with 100,000 links, a page reads what it returns through the index
// of the list, for the first page and for a later one, with the plan made for
// the values and with the one made for any value.
func TestListPlan(t *testing.T) {
	t.Parallel()
	for name, spread := range map[string]struct {
		owners int
		// newer links of another account, on top of the 100,000.
		newer int
	}{
		"one account":                   {1, 0},
		"one account before all others": {1, 20000},
		"many accounts":                 {1000, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := testkit.Postgres(t)
			ctx := t.Context()
			_, err := db.Pool.Exec(ctx, `INSERT INTO links (owner_id, key, destination)
				SELECT ('0190b3c4-0000-7000-8000-' || lpad((1 + i % $1::int)::text, 12, '0'))::uuid,
					'k' || lpad(i::text, 6, '0'), 'https://example.com/'
				FROM generate_series(1, 100000) AS i`, spread.owners)
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.Pool.Exec(ctx, `INSERT INTO links (owner_id, key, destination)
				SELECT $2::uuid, 'z' || lpad(i::text, 6, '0'), 'https://example.com/'
				FROM generate_series(1, $1::int) AS i`, spread.newer, other)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Pool.Exec(ctx, "VACUUM ANALYZE links"); err != nil {
				t.Fatal(err)
			}

			config, err := pgxpool.ParseConfig(db.DSN)
			if err != nil {
				t.Fatal(err)
			}
			trace := &recorded{}
			config.ConnConfig.Tracer = trace
			pool, err := pgxpool.NewWithConfig(ctx, config)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			mux := newModuleMux(t, pool)
			f := &fixture{mux: mux}

			query := "?limit=20"
			for _, page := range []string{"first", "later"} {
				got := f.page(t, owner, query)
				if len(got.Items) != 20 || got.NextCursor == nil {
					t.Fatalf("%s page: %d items", page, len(got.Items))
				}
				for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
					scan := explain(t, pool, mode, trace)
					// 21 rows: the page and the one that tells that more follow.
					if scan.Type != "Index Scan" || scan.Index != "links_owner_id_idx" || scan.Direction != "Backward" ||
						!strings.Contains(scan.Condition, "ROW(owner_id, id) <") || !strings.Contains(scan.Condition, "owner_id >=") ||
						scan.Rows != 21 || scan.Filtered != 0 || scan.Hit+scan.Read > 30 {
						t.Errorf("%s page, %s: %+v", page, mode, scan)
					}
					t.Logf("%s page, %s: %s %s, %v rows, %d buffers", page, mode, scan.Type, scan.Index, scan.Rows, scan.Hit+scan.Read)
				}
				query = "?limit=20&cursor=" + *got.NextCursor
			}
		})
	}
}

// explain runs the recorded statement under a plan mode, and returns the node
// under its limit, which must be all there is.
func explain(t *testing.T, pool *pgxpool.Pool, mode string, trace *recorded) planNode {
	t.Helper()
	ctx := t.Context()
	trace.mu.Lock()
	statement, args := trace.sql, trace.args
	trace.mu.Unlock()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, "SET LOCAL plan_cache_mode = "+mode); err != nil {
		t.Fatal(err)
	}
	var encoded []byte
	if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+statement, args...).Scan(&encoded); err != nil {
		t.Fatal(err)
	}
	var plans []struct{ Plan planNode }
	if err := json.Unmarshal(encoded, &plans); err != nil {
		t.Fatal(err)
	}
	limit := plans[0].Plan
	if limit.Type != "Limit" || len(limit.Plans) != 1 || len(limit.Plans[0].Plans) != 0 {
		t.Fatalf("%s: plan = %s", mode, encoded)
	}
	return limit.Plans[0]
}

// The index of the list is built on a table that has links, goes away with Down
// and comes back with Up.
func TestListIndexMigration(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	database := testkit.Postgres(t)
	conn, err := sql.Open("pgx", database.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("../../migrations"))
	if err != nil {
		t.Fatal(err)
	}
	// Valid indexes of that name.
	indexes := func() (n int) {
		t.Helper()
		err := database.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_index
			WHERE indexrelid = to_regclass('links_owner_id_idx') AND indisvalid`).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if indexes() != 1 {
		t.Fatal("no index after Up")
	}
	const before = 20261225300000
	for round := range 2 {
		if _, err := provider.DownTo(ctx, before); err != nil {
			t.Fatalf("down: %v", err)
		}
		if indexes() != 0 {
			t.Fatal("the index survives Down")
		}
		if _, err := database.Pool.Exec(ctx, `INSERT INTO links (owner_id, key, destination)
			SELECT uuidv7(), 'r' || lpad((i + $1)::text, 6, '0'), 'https://example.com/' FROM generate_series(1, 1000) AS i`,
			round*1000); err != nil {
			t.Fatal(err)
		}
		if _, err := provider.Up(ctx); err != nil {
			t.Fatalf("up: %v", err)
		}
		if indexes() != 1 {
			t.Fatal("no index after Up again")
		}
	}
}
