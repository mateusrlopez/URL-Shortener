package links_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

func TestResolveAliasThroughItsClaim(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	store := links.NewStore(db.Pool)
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "again", Destination: "https://example.com/first"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "again", Destination: "https://example.com/second"})

	target, err := store.ResolveAlias(t.Context(), "AgAiN")
	if err != nil || target.Destination != "https://example.com/second" {
		t.Errorf("ResolveAlias = %q, %v; want the link that holds the claim", target.Destination, err)
	}
	if target.LinkID == (links.ID{}) {
		t.Error("ResolveAlias returned no link ID")
	}

	// An alias without a claim is not found, although a link carries it.
	if _, err := db.Pool.Exec(t.Context(), "DELETE FROM alias_claims"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResolveAlias(t.Context(), "again"); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("ResolveAlias without a claim: %v, want ErrNotFound", err)
	}
}

func TestInsertMissingKeyLinksKeepsWhatExists(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	store := links.NewStore(db.Pool)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "taken00", Destination: "https://example.com/original"})

	created, err := store.InsertMissingKeyLinks(t.Context(), links.ID{15: 1}, []links.KeyLink{
		{Key: "taken00", Destination: "https://example.com/other"},
		{Key: "fresh00", Destination: "https://example.com/new"},
	})
	if err != nil || created != 1 {
		t.Fatalf("InsertMissingKeyLinks = %d, %v; want 1", created, err)
	}
	for key, want := range map[string]string{"taken00": "https://example.com/original", "fresh00": "https://example.com/new"} {
		target, err := store.ResolveKey(t.Context(), key)
		if err != nil || target.Destination != want {
			t.Errorf("ResolveKey(%s) = %q, %v; want %q", key, target.Destination, err, want)
		}
	}
}

// recorder keeps the queries that a pool runs, with their arguments.
type recorder struct {
	sql  []string
	args [][]any
}

func (r *recorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	r.sql = append(r.sql, data.SQL)
	r.args = append(r.args, data.Args)
	return ctx
}

func (*recorder) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// With 100,000 links of each kind, both lookups go through indexes. The plan
// is the one of the very statement that the Store sends.
func TestLookupsUseIndexes(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	_, err := db.Pool.Exec(t.Context(), `
		INSERT INTO links (owner_id, key, destination)
		SELECT uuidv7(), lpad(n::text, 7, '0'), 'https://example.com/' || n FROM generate_series(1, 100000) AS n;
		INSERT INTO links (owner_id, alias, destination)
		SELECT uuidv7(), 'alias-' || n, 'https://example.com/' || n FROM generate_series(1, 100000) AS n;
		INSERT INTO alias_claims (alias, link_id) SELECT alias, id FROM links WHERE alias IS NOT NULL;
		ANALYZE links, alias_claims;`)
	if err != nil {
		t.Fatalf("fill the tables: %v", err)
	}

	config, err := pgxpool.ParseConfig(db.DSN)
	if err != nil {
		t.Fatal(err)
	}
	sent := &recorder{}
	config.ConnConfig.Tracer = sent
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := links.NewStore(pool)
	if _, err := store.ResolveKey(t.Context(), "0050000"); err != nil {
		t.Fatalf("ResolveKey: %v", err)
	}
	if _, err := store.ResolveAlias(t.Context(), "alias-50000"); err != nil {
		t.Fatalf("ResolveAlias: %v", err)
	}
	if len(sent.sql) != 2 {
		t.Fatalf("queries sent = %d, want 2", len(sent.sql))
	}

	for i, indexes := range [][]string{
		{"links_key_unique"},
		{"alias_claims_pkey", "links_pkey"},
	} {
		rows, err := db.Pool.Query(t.Context(), "EXPLAIN "+sent.sql[i], sent.args[i]...)
		if err != nil {
			t.Fatalf("explain: %v", err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("explain: %v", err)
		}
		plan := strings.Join(lines, "\n")
		t.Logf("plan:\n%s", plan)
		missing := slices.ContainsFunc(indexes, func(index string) bool { return !strings.Contains(plan, index) })
		if missing || strings.Contains(plan, "Seq Scan") {
			t.Errorf("plan does not use %v:\n%s", indexes, plan)
		}
	}
}
