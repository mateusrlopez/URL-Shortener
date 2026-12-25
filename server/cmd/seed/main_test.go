package main

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

func TestRule(t *testing.T) {
	// Fixed values: slice 11 computes the same ones without reading the database.
	for i, key := range map[int]string{0: "1DJcy1p", 1: "2QdFw3e", 99_999: "KMtxbe4"} {
		if got := link(i); got.Key != key {
			t.Errorf("link(%d).Key = %q, want %q", i, got.Key, key)
		}
	}
	if got := link(42).Destination; got != "https://example.com/seed/42" {
		t.Errorf("link(42).Destination = %q", got)
	}
	// Every product is exact in a JavaScript number.
	if linkCount*multiplier >= 1<<53 {
		t.Error("a product reaches 2^53")
	}
	if keySpace != uint64(math.Pow(62, keyLength)) {
		t.Error("keySpace is not 62^keyLength")
	}
	seen := make(map[string]bool, linkCount)
	for i := range linkCount {
		seen[link(i).Key] = true
	}
	if len(seen) != linkCount {
		t.Errorf("distinct keys = %d, want %d", len(seen), linkCount)
	}
}

// Seeding fills the database with 100,000 links that resolve, and doing it
// again leaves exactly the same links.
func TestSeedTwice(t *testing.T) {
	db := testkit.Postgres(t)
	env := map[string]string{"DATABASE_URL": db.DSN, "REDIS_CACHE_ADDR": "redis-cache:6379",
		"REDIS_STATE_ADDR": "redis-state:6379",
		"JWT_SECRET":       "a fictitious secret of at least 32 bytes",
		"BLOCKLIST_FILE":   "blocklist.txt"}
	lookup := func(name string) (string, bool) {
		value, ok := env[name]
		return value, ok
	}
	seeded := func() (created, duration float64) {
		t.Helper()
		var out bytes.Buffer
		if code := run(t.Context(), lookup, &out); code != 0 {
			t.Fatalf("exit code = %d: %s", code, &out)
		}
		var record map[string]any
		if err := json.Unmarshal(out.Bytes(), &record); err != nil {
			t.Fatalf("log: %v: %s", err, &out)
		}
		created, _ = record["created"].(float64)
		duration, _ = record["duration_ms"].(float64)
		return created, duration
	}
	// Every row, with its ID and times.
	fingerprint := func() (count int, sum string) {
		t.Helper()
		err := db.Pool.QueryRow(t.Context(),
			"SELECT count(*), md5(string_agg(links::text, ',' ORDER BY key)) FROM links").Scan(&count, &sum)
		if err != nil {
			t.Fatal(err)
		}
		return count, sum
	}

	created, duration := seeded()
	t.Logf("first run: %.0f ms", duration)
	count, sum := fingerprint()
	if created != linkCount || count != linkCount {
		t.Fatalf("first run: created %.0f, links %d; want %d", created, count, linkCount)
	}
	created, duration = seeded()
	t.Logf("second run: %.0f ms", duration)
	if againCount, againSum := fingerprint(); created != 0 || againCount != count || againSum != sum {
		t.Errorf("second run: created %.0f, links %d, same = %v", created, againCount, againSum == sum)
	}

	store := links.NewStore(db.Pool)
	for _, i := range []int{0, 4_999, 5_000, 99_999} {
		want := link(i)
		target, err := store.ResolveKey(t.Context(), want.Key)
		if err != nil || target.Destination != want.Destination || target.ExpiresAt != nil || target.DeactivatedAt != nil {
			t.Errorf("link %d = %+v, %v; want %q, active", i, target, err, want.Destination)
		}
	}
}

func TestSeedRefusesInvalidConfiguration(t *testing.T) {
	var out bytes.Buffer
	code := run(t.Context(), func(string) (string, bool) { return "", false }, &out)
	if code != 1 || !strings.Contains(out.String(), "DATABASE_URL") {
		t.Errorf("run = %d %s, want 1 and the variable", code, &out)
	}
}
