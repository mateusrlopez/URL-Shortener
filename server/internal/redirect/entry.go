package redirect

import (
	"encoding/binary"
	"hash/crc32"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
)

// An entry of the cache, in big-endian:
//
//	0       format version
//	1       which of the two times the link has
//	2..10   end of the entry, in Unix milliseconds
//	10..26  link ID
//	26..34  expiration, in Unix microseconds, as PostgreSQL keeps it
//	34..42  deactivation, in Unix microseconds
//	42..    destination, byte for byte
//	last 4  CRC-32C of everything before
//
// A change of the format takes a new version, in entryVersion and in the prefix
// of the Redis keys, so that two versions of the server running at once do not
// overwrite each other's entries.
const (
	entryVersion = 1
	entryHeader  = 42
	entrySum     = 4

	hasExpiration   = 1 << 0
	hasDeactivation = 1 << 1
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

func encodeEntry(target links.Target, end time.Time) []byte {
	b := make([]byte, entryHeader, entryHeader+len(target.Destination)+entrySum)
	b[0] = entryVersion
	binary.BigEndian.PutUint64(b[2:], uint64(end.UnixMilli()))
	copy(b[10:], target.LinkID[:])
	if t := target.ExpiresAt; t != nil {
		b[1] |= hasExpiration
		binary.BigEndian.PutUint64(b[26:], uint64(t.UnixMicro()))
	}
	if t := target.DeactivatedAt; t != nil {
		b[1] |= hasDeactivation
		binary.BigEndian.PutUint64(b[34:], uint64(t.UnixMicro()))
	}
	b = append(b, target.Destination...)
	return binary.BigEndian.AppendUint32(b, crc32.Checksum(b, castagnoli))
}

// decodeEntry returns what an entry holds and when it ends. It is not ok for
// anything that encodeEntry of this version did not write.
func decodeEntry(b []byte) (target links.Target, end time.Time, ok bool) {
	if len(b) < entryHeader+entrySum {
		return links.Target{}, time.Time{}, false
	}
	b, sum := b[:len(b)-entrySum], binary.BigEndian.Uint32(b[len(b)-entrySum:])
	if crc32.Checksum(b, castagnoli) != sum || b[0] != entryVersion || b[1]&^(hasExpiration|hasDeactivation) != 0 {
		return links.Target{}, time.Time{}, false
	}
	micros := func(offset int) *time.Time {
		t := time.UnixMicro(int64(binary.BigEndian.Uint64(b[offset:]))).UTC()
		return &t
	}
	copy(target.LinkID[:], b[10:26])
	if b[1]&hasExpiration != 0 {
		target.ExpiresAt = micros(26)
	}
	if b[1]&hasDeactivation != 0 {
		target.DeactivatedAt = micros(34)
	}
	target.Destination = string(b[entryHeader:])
	return target, time.UnixMilli(int64(binary.BigEndian.Uint64(b[2:]))), true
}
