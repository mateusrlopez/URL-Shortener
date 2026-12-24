package redirect_test

import (
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/redirect"
)

// The two times keep the microsecond that PostgreSQL keeps, and the
// destination every byte.
func TestEntryRoundTrip(t *testing.T) {
	t.Parallel()
	expires := time.Date(2030, 1, 2, 3, 4, 5, 123456000, time.UTC)
	deactivated := time.Date(1969, 12, 31, 23, 59, 59, 999999000, time.UTC)
	end := time.Date(2030, 1, 1, 0, 0, 5, 999999999, time.UTC)

	for name, target := range map[string]links.Target{
		"no times":    {LinkID: links.ID{1, 2, 15: 16}, Destination: "https://example.com/"},
		"expires":     {Destination: "https://example.com/é🙂 \x00\r\n", ExpiresAt: &expires},
		"deactivated": {Destination: "x", DeactivatedAt: &deactivated},
		"both":        {Destination: "x", ExpiresAt: &expires, DeactivatedAt: &deactivated},
	} {
		got, gotEnd, ok := redirect.DecodeEntry(redirect.EncodeEntry(target, end))
		if !ok {
			t.Fatalf("%s: not decoded", name)
		}
		same := func(a, b *time.Time) bool { return a == nil && b == nil || a != nil && b != nil && a.Equal(*b) }
		if got.LinkID != target.LinkID || got.Destination != target.Destination ||
			!same(got.ExpiresAt, target.ExpiresAt) || !same(got.DeactivatedAt, target.DeactivatedAt) {
			t.Errorf("%s: got %+v, want %+v", name, got, target)
		}
		// Never after the end that was given.
		if gotEnd.After(end) || end.Sub(gotEnd) >= time.Millisecond {
			t.Errorf("%s: end = %s, want %s rounded down", name, gotEnd, end)
		}
	}
}

// Anything but what was written is refused: cut, extended or changed.
func TestDamagedEntryIsNotDecoded(t *testing.T) {
	t.Parallel()
	expires := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	entry := redirect.EncodeEntry(links.Target{Destination: "https://example.com/path", ExpiresAt: &expires}, expires)
	refused := func(what string, b []byte) {
		t.Helper()
		if _, _, ok := redirect.DecodeEntry(b); ok {
			t.Errorf("%s was decoded", what)
		}
	}
	for n := range len(entry) {
		refused("a cut entry", entry[:n])
	}
	refused("a longer entry", append(append([]byte{}, entry...), 'x'))
	for i := range entry {
		for bit := range 8 {
			damaged := append([]byte{}, entry...)
			damaged[i] ^= 1 << bit
			refused("a changed entry", damaged)
		}
	}
}
