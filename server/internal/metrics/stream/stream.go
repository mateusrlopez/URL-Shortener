// Package stream is the format of an event in the stream of redis-state, which
// package ingest writes and the consumers read. Each event is one entry, so the
// length of the stream is the number of pending events.
package stream

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
)

// Key is the name of the stream in redis-state.
const Key = "events"

// version is that of the format. A change that an older reader would misread
// takes a new one, which readers have to know before anything writes it.
const version = "1"

// The fields of an entry. Redis keeps any bytes, so the headers are stored as
// they came: what PostgreSQL refuses in them is replaced by store.
const (
	fieldVersion   = "v"
	fieldID        = "id"   // 16 bytes
	fieldAt        = "at"   // microseconds since 1970, in UTC
	fieldLink      = "link" // 16 bytes
	fieldReferrer  = "ref"  // raw
	fieldUserAgent = "ua"   // raw
	fieldIP        = "ip"   // the address as text, empty when there is none
)

// Fields is the number of values that Encode appends: a name and a value for
// each field.
const Fields = 14

// Encode appends to dst the entry of event, as the arguments of XADD.
func Encode(dst []any, event store.Event) []any {
	ip := ""
	if event.IP.IsValid() {
		ip = event.IP.String()
	}
	return append(dst,
		fieldVersion, version,
		fieldID, event.ID[:],
		fieldAt, event.At.UnixMicro(),
		fieldLink, event.LinkID[:],
		fieldReferrer, event.Referrer,
		fieldUserAgent, event.UserAgent,
		fieldIP, ip,
	)
}

// ErrMalformed means that an entry is not an event of a known format. Reading
// it again gives the same error.
var ErrMalformed = errors.New("malformed event in the stream")

// Decode reads the values of one entry, as go-redis returns them in
// XMessage.Values. Its errors wrap ErrMalformed and name the field, never its
// value.
func Decode(values map[string]any) (store.Event, error) {
	var event store.Event
	var err error
	// field returns a field, and keeps the first failure.
	field := func(name string) string {
		value, ok := values[name].(string)
		if !ok && err == nil {
			err = malformed(name)
		}
		return value
	}
	if v := field(fieldVersion); err == nil && v != version {
		err = malformed(fieldVersion)
	}
	id, at, link := field(fieldID), field(fieldAt), field(fieldLink)
	event.Referrer, event.UserAgent = field(fieldReferrer), field(fieldUserAgent)
	ip := field(fieldIP)
	if err != nil {
		return store.Event{}, err
	}

	if len(id) != len(event.ID) {
		return store.Event{}, malformed(fieldID)
	}
	copy(event.ID[:], id)
	if len(link) != len(event.LinkID) {
		return store.Event{}, malformed(fieldLink)
	}
	copy(event.LinkID[:], link)
	micros, parseErr := strconv.ParseInt(at, 10, 64)
	if parseErr != nil {
		return store.Event{}, malformed(fieldAt)
	}
	event.At = time.UnixMicro(micros).UTC()
	if ip != "" {
		if event.IP, parseErr = netip.ParseAddr(ip); parseErr != nil {
			return store.Event{}, malformed(fieldIP)
		}
	}
	return event, nil
}

func malformed(field string) error {
	return fmt.Errorf("%w: field %q", ErrMalformed, field)
}
