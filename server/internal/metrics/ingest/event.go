package ingest

import (
	"crypto/rand"
	"net/netip"
	"strings"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
)

// The most characters kept of each header (docs/architecture.md).
const (
	maxReferrer  = 2048
	maxUserAgent = 512
)

// newEvent is the event of a visit at the instant at.
func newEvent(at time.Time, link links.ID, referrer, userAgent, ip string) store.Event {
	event := store.Event{
		// Cut to what is stored, so that every delivery carries the same
		// instant (see precision in store).
		At:        at.UTC().Truncate(time.Microsecond),
		LinkID:    link,
		Referrer:  truncate(referrer, maxReferrer),
		UserAgent: truncate(userAgent, maxUserAgent),
		IP:        address(ip),
	}
	// A UUID of version 4: crypto/rand.Read never fails.
	_, _ = rand.Read(event.ID[:])
	event.ID[6] = event.ID[6]&0x0f | 0x40
	event.ID[8] = event.ID[8]&0x3f | 0x80
	return event
}

// truncate keeps the first n characters of s. A byte that is not UTF-8 counts
// as one character. The result is a copy, so that a short piece of a long
// header does not keep the whole of it in the buffer.
func truncate(s string, n int) string {
	for i := range s {
		if n == 0 {
			s = s[:i]
			break
		}
		n--
	}
	return strings.Clone(s)
}

// address reads the value of X-Real-IP. Without a valid one it is the zero
// Addr: the event is still recorded, with no address. The address of the
// connection is not a fallback, being that of the proxy.
func address(value string) netip.Addr {
	ip, err := netip.ParseAddr(value)
	if err != nil {
		return netip.Addr{}
	}
	// A zone is free text, and means nothing outside its host.
	return ip.WithZone("").Unmap()
}
