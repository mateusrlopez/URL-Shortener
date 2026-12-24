package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/stream"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// AC-EVT-04, AC-OPS-08 (partial): a visit is stored within 2 s by the consumer
// of an instance, which counts it and shows what is pending.
func TestVisitsAreStored(t *testing.T) {
	db, cache, state := testkit.Postgres(t), testkit.RedisCache(t), testkit.RedisState(t)
	linkstest.Insert(t, db.Pool, linkstest.Link{Key: "events1"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Alias: "events"})
	s := startConfig(t, config.Config{
		Database: testDatabase(db.DSN), RedisCache: testRedis(cache.Addr), RedisState: testRedis(state.Addr),
		// The defaults of the consumer.
		Consumer: config.Consumer{
			BatchSize: 1000, BatchWait: 500 * time.Millisecond, ClaimAfter: 30 * time.Second, MaxDeliveries: 5,
		},
		Ingest: fastIngest, ShutdownTimeout: waitLimit,
	}, nil)
	s.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	waitPartitions(t, db.Pool)

	began := time.Now()
	visit(t, s, 5)
	var stored int
	for stored != 10 {
		if err := db.Pool.QueryRow(t.Context(), "SELECT count(*) FROM access_events").Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if time.Since(began) > 2*time.Second {
			t.Fatalf("%d events stored after %s, want 10", stored, time.Since(began))
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The gauge is read once a second.
	for deadline := time.Now().Add(waitLimit); ; time.Sleep(20 * time.Millisecond) {
		v := events(t, s)
		if v["events_stored_total"] == 10 && v["events_pending"] == 0 && v["events_duplicate_total"] == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("metrics = %v", v)
		}
	}
}

// AC-OPS-07: a shutdown ends the consumer, which leaves the group, before the
// client of redis-state and the pools close.
func TestShutdownStopsTheConsumer(t *testing.T) {
	db, state := testkit.Postgres(t), testkit.RedisState(t)
	s := startConfig(t, config.Config{
		Database: testDatabase(db.DSN), RedisState: testRedis(state.Addr), ShutdownTimeout: waitLimit,
	}, nil)
	consumers := func() int {
		return len(state.Client.XInfoConsumers(t.Context(), stream.Key, "consumers").Val())
	}
	for deadline := time.Now().Add(waitLimit); consumers() != 1; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d consumers, want 1", consumers())
		}
	}

	s.stop()
	if err := receive(t, s.done); err != nil {
		t.Errorf("serve = %v, want nil", err)
	}
	if n := consumers(); n != 0 {
		t.Errorf("%d consumers after the shutdown, want none", n)
	}
}
