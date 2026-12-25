package eventlist

import (
	"encoding/base64"
	"encoding/binary"
	"net/url"
	"strconv"
	"time"
)

const (
	// The page size of a list, as the contract says.
	defaultPageSize = 20
	maxPageSize     = 100
)

// position is where a page ends in the order of the list, by time and then by
// event ID. A page has the visits before it.
type position struct {
	at time.Time
	id [16]byte
}

// firstPage is after every visit: no time of an event gets near it.
var firstPage = position{
	at: time.Date(9999, time.January, 1, 0, 0, 0, 0, time.UTC),
	id: [16]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
}

// A cursor is the position of the last visit of a page: its time in
// microseconds since 1970, the precision of the database, and its ID. It is
// opaque to clients and says nothing about the link: the query does, by the
// link of the route.
const cursorSize = 8 + 16

var cursorEncoding = base64.RawURLEncoding.Strict()

func (p position) cursor() string {
	var data [cursorSize]byte
	binary.BigEndian.PutUint64(data[:8], uint64(p.at.UnixMicro()))
	copy(data[8:], p.id[:])
	return cursorEncoding.EncodeToString(data[:])
}

// parseCursor reads a cursor. A time outside the range of firstPage is no
// cursor of this list, and could be out of the range of the database.
func parseCursor(text string) (position, bool) {
	// The decoder skips line breaks, so the length of the text counts too.
	if len(text) != cursorEncoding.EncodedLen(cursorSize) {
		return position{}, false
	}
	data, err := cursorEncoding.DecodeString(text)
	if err != nil || len(data) != cursorSize {
		return position{}, false
	}
	micros := binary.BigEndian.Uint64(data[:8])
	if micros > uint64(firstPage.at.UnixMicro()) {
		return position{}, false
	}
	p := position{at: time.UnixMicro(int64(micros)).UTC()}
	copy(p.id[:], data[8:])
	return p, true
}

// pageOf reads the position and the size of a page from a query string, as the
// list of links does. A parameter that is absent has its default, and one that
// is present is valid and given once.
func pageOf(rawQuery string) (before position, size int32, ok bool) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return position{}, 0, false
	}
	before, size = firstPage, defaultPageSize
	if values, given := query["limit"]; given {
		n, err := strconv.ParseUint(values[0], 10, 32)
		if len(values) != 1 || err != nil || n < 1 || n > maxPageSize {
			return position{}, 0, false
		}
		size = int32(n)
	}
	if values, given := query["cursor"]; given {
		if len(values) != 1 {
			return position{}, 0, false
		}
		if before, ok = parseCursor(values[0]); !ok {
			return position{}, 0, false
		}
	}
	return before, size, true
}
