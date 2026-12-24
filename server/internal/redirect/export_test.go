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

// SetBreakerClock replaces the time that measures the pause of the breaker.
func (c *Cache) SetBreakerClock(now func() time.Time) { c.breaker.now = now }

// TakePlace fills one place of the read limit, as a running read does.
func (c *Cache) TakePlace() { c.places <- struct{}{} }

// Errors that only the package sees otherwise.
var ErrReadLimit = errReadLimit

// AgeRedisReport makes the last line about Redis old enough for another.
func (c *Cache) AgeRedisReport() {
	c.redisFailures.mu.Lock()
	defer c.redisFailures.mu.Unlock()
	c.redisFailures.last = c.redisFailures.last.Add(-reportEvery)
}
