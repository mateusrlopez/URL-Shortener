package stream_test

import (
	"errors"
	"maps"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/stream"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

func event() store.Event {
	return store.Event{
		ID:        [16]byte{0, 1, 2, 0xff, 4, 5, 0x40, 7, 0x80, 9, 10, 11, 12, 13, 14, 15},
		At:        time.Date(2026, 12, 24, 23, 59, 59, 999_999_000, time.UTC),
		LinkID:    [16]byte{9, 0, 0xfe, 3},
		Referrer:  "https://example.com/é€😀?\xff\x00end\r\n",
		UserAgent: "agent \x00\xc3",
		IP:        netip.MustParseAddr("2001:db8::1"),
	}
}

// read writes event to a Redis and reads it back, as a consumer does.
func read(t *testing.T, client *redis.Client, event store.Event) map[string]any {
	t.Helper()
	args := stream.Encode(nil, event)
	if len(args) != stream.Fields {
		t.Fatalf("Encode gave %d values, want %d", len(args), stream.Fields)
	}
	if err := client.Del(t.Context(), stream.Key).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.XAdd(t.Context(), &redis.XAddArgs{Stream: stream.Key, Values: args}).Err(); err != nil {
		t.Fatal(err)
	}
	messages, err := client.XRange(t.Context(), stream.Key, "-", "+").Result()
	if err != nil || len(messages) != 1 {
		t.Fatalf("XRANGE = %d messages, %v", len(messages), err)
	}
	return messages[0].Values
}

// What is written is what is read, headers byte for byte and the instant to the
// microsecond, so that every delivery of an event is the same (AC-EVT-01).
func TestRoundTrip(t *testing.T) {
	client := testkit.RedisState(t).Client
	full := event()
	empty := event()
	empty.Referrer, empty.UserAgent, empty.IP = "", "", netip.Addr{}
	v4 := event()
	v4.IP = netip.MustParseAddr("192.0.2.1")
	long := event()
	long.Referrer = strings.Repeat("😀", 2048)

	for name, want := range map[string]store.Event{"full": full, "empty": empty, "IPv4": v4, "long": long} {
		values := read(t, client, want)
		for range 2 {
			got, err := stream.Decode(values)
			if err != nil || got != want {
				t.Errorf("%s: Decode = %+v, %v; want %+v", name, got, err, want)
			}
		}
	}
}

func TestDecodeRefusesMalformedEntries(t *testing.T) {
	client := testkit.RedisState(t).Client
	good := read(t, client, event())
	change := func(field string, value any) map[string]any {
		values := maps.Clone(good)
		values[field] = value
		return values
	}
	tests := map[string]map[string]any{
		"nil":             nil,
		"empty":           {},
		"unknown version": change("v", "2"),
		"short id":        change("id", "123"),
		"long link":       change("link", strings.Repeat("x", 17)),
		"instant":         change("at", "yesterday"),
		"huge instant":    change("at", "9"+strconv.FormatInt(1<<62, 10)),
		"address":         change("ip", "secret-value"),
		"not a string":    change("ref", 1),
	}
	for field := range good {
		values := maps.Clone(good)
		delete(values, field)
		tests["without "+field] = values
	}
	for name, values := range tests {
		got, err := stream.Decode(values)
		if !errors.Is(err, stream.ErrMalformed) || got != (store.Event{}) {
			t.Errorf("%s: Decode = %+v, %v; want ErrMalformed", name, got, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret-value") {
			t.Errorf("%s: the error carries the value: %v", name, err)
		}
	}
}
