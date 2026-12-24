package redirect

import "time"

// SetClock replaces the time that the cache reads.
func (c *Cache) SetClock(now func() time.Time) { c.now = now }

// OnWaiting calls f each time a request starts waiting for a read.
func (c *Cache) OnWaiting(f func()) { c.waiting = f }

var (
	EncodeEntry = encodeEntry
	DecodeEntry = decodeEntry
)
