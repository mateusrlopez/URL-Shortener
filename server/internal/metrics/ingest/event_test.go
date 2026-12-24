package ingest

import (
	"net/netip"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
)

func TestNewEvent(t *testing.T) {
	at := time.Date(2026, 12, 24, 10, 0, 0, 123_456_789, time.FixedZone("x", 3600))
	event := newEvent(at, links.ID{1}, "r", "u", "192.0.2.1")
	if want := time.Date(2026, 12, 24, 9, 0, 0, 123_456_000, time.UTC); event.At != want {
		t.Errorf("At = %v, want %v, cut to microseconds", event.At, want)
	}
	if event.LinkID != (links.ID{1}) || event.Referrer != "r" || event.UserAgent != "u" {
		t.Errorf("event = %+v", event)
	}
	// A UUID of version 4, random.
	seen := map[[16]byte]bool{}
	for range 1000 {
		id := newEvent(at, links.ID{}, "", "", "").ID
		if id[6]>>4 != 4 || id[8]>>6 != 2 {
			t.Fatalf("ID %x is not a UUID of version 4", id)
		}
		seen[id] = true
	}
	if len(seen) != 1000 {
		t.Errorf("%d distinct IDs of 1000", len(seen))
	}
}

// Referrer and user agent are cut to 2,048 and 512 characters, without splitting
// one; a byte that is not UTF-8 is a character, and stays as it is.
func TestHeadersAreCut(t *testing.T) {
	for name, test := range map[string]struct{ header, referrer, userAgent string }{
		"empty":   {"", "", ""},
		"short":   {"é\x00\xff", "é\x00\xff", "é\x00\xff"},
		"ASCII":   {strings.Repeat("a", 5000), strings.Repeat("a", 2048), strings.Repeat("a", 512)},
		"4 bytes": {strings.Repeat("😀", 2049), strings.Repeat("😀", 2048), strings.Repeat("😀", 512)},
		"at the cut": {
			strings.Repeat("a", 511) + "€€",
			strings.Repeat("a", 511) + "€€",
			strings.Repeat("a", 511) + "€",
		},
		"invalid UTF-8": {strings.Repeat("\xff", 3000), strings.Repeat("\xff", 2048), strings.Repeat("\xff", 512)},
		"NUL":           {strings.Repeat("\x00", 1<<20), strings.Repeat("\x00", 2048), strings.Repeat("\x00", 512)},
	} {
		event := newEvent(time.Now(), links.ID{}, test.header, test.header, "")
		if event.Referrer != test.referrer {
			t.Errorf("%s: referrer of %d bytes, want %d", name, len(event.Referrer), len(test.referrer))
		}
		if event.UserAgent != test.userAgent {
			t.Errorf("%s: user agent of %d bytes, want %d", name, len(event.UserAgent), len(test.userAgent))
		}
		if utf8.ValidString(test.header) && (!utf8.ValidString(event.Referrer) || !utf8.ValidString(event.UserAgent)) {
			t.Errorf("%s: a character was split", name)
		}
	}
}

// A cut header is a copy: a piece of the original would keep all of it in the
// buffer, which holds thousands of events.
func TestCutHeadersDoNotKeepTheOriginal(t *testing.T) {
	long := strings.Repeat("a", 1<<20)
	event := newEvent(time.Now(), links.ID{}, long, long, "")
	if unsafe.StringData(event.Referrer) == unsafe.StringData(long) ||
		unsafe.StringData(event.UserAgent) == unsafe.StringData(long) {
		t.Error("a cut header shares the memory of the original")
	}
}

// AC-EVT-03: the address is the one of X-Real-IP, or none.
func TestAddress(t *testing.T) {
	for value, want := range map[string]string{
		"192.0.2.1":           "192.0.2.1",
		"2001:db8::1":         "2001:db8::1",
		"::ffff:192.0.2.1":    "192.0.2.1",
		"fe80::1%eth0":        "fe80::1",
		"":                    "",
		"unknown":             "",
		"192.0.2.1, 10.0.0.1": "",
		"192.0.2.1:80":        "",
	} {
		got := newEvent(time.Now(), links.ID{}, "", "", value).IP
		var expected netip.Addr
		if want != "" {
			expected = netip.MustParseAddr(want)
		}
		if got != expected {
			t.Errorf("%q: IP = %v, want %v", value, got, expected)
		}
	}
}
