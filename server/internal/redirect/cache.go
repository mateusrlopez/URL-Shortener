package redirect

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
)

// cacheLifetime is how long what was read from the database may be served,
// counted from the start of that read. It is a requirement, not a setting
// (AC-RED-07, AC-OPS-03).
const cacheLifetime = 5 * time.Second

// The prefixes of the Redis keys. Keys and aliases are apart, and the version
// is the one of the entry format.
const (
	keyPrefix   = "link:v1:key:"
	aliasPrefix = "link:v1:alias:"
)

// CacheMetrics counts what happens to the cache. Every lookup is exactly one of
// a hit, a miss or an error.
type CacheMetrics interface {
	CacheHit()
	CacheMiss()
	CacheError()
	CacheWriteFailed()
}

// Cache is a Links that keeps in Redis what it reads from another, and merges
// the identical reads that run at the same time in this process. Addresses that
// no link has are not kept.
//
// A Redis that fails or is slow only costs its time limit: the link is read
// from next, and a failed write fails nothing.
type Cache struct {
	next    Links
	client  *redis.Client
	timeout time.Duration
	metrics CacheMetrics

	reads singleflight.Group
	// sequence orders the arrival of requests and the start of reads.
	sequence atomic.Uint64
	// now is time.Now outside tests.
	now func() time.Time
	// waiting, in tests, is told that a request is waiting for a read.
	waiting func()
}

// NewCache returns a Cache in front of next. Each call to Redis takes at most
// timeout.
func NewCache(next Links, client *redis.Client, timeout time.Duration, metrics CacheMetrics) *Cache {
	return &Cache{
		next: next, client: client, timeout: timeout, metrics: metrics,
		now: time.Now, waiting: func() {},
	}
}

// ResolveKey is Links.ResolveKey. A key that cannot exist reaches neither Redis
// nor the database.
func (c *Cache) ResolveKey(ctx context.Context, key string) (links.Target, error) {
	if !validKey(key) {
		return links.Target{}, links.ErrNotFound
	}
	return c.resolve(ctx, keyPrefix+key, func(ctx context.Context) (links.Target, error) {
		return c.next.ResolveKey(ctx, key)
	})
}

// ResolveAlias is Links.ResolveAlias. An alias that cannot exist reaches
// neither Redis nor the database.
func (c *Cache) ResolveAlias(ctx context.Context, alias string) (links.Target, error) {
	// Checked before lowering the case, which would turn some letters outside
	// ASCII into ASCII ones, and so into another link.
	if !validAlias(alias) {
		return links.Target{}, links.ErrNotFound
	}
	alias = strings.ToLower(alias)
	return c.resolve(ctx, aliasPrefix+alias, func(ctx context.Context) (links.Target, error) {
		return c.next.ResolveAlias(ctx, alias)
	})
}

// read is one read of the database, whose result every request that waited for
// it shares.
type read struct {
	sequence uint64
	started  time.Time
	target   links.Target
	err      error
	// stored makes one of the requests write the entry.
	stored sync.Once
}

type loader func(context.Context) (links.Target, error)

func (c *Cache) resolve(ctx context.Context, name string, load loader) (links.Target, error) {
	arrival := c.sequence.Add(1)
	if target, ok := c.lookup(ctx, name); ok {
		return target, nil
	}
	for {
		results := c.reads.DoChan(name, func() (any, error) {
			return c.read(ctx, load), nil
		})
		c.waiting()
		var r *read
		select {
		case <-ctx.Done():
			return links.Target{}, fmt.Errorf("wait for the read of a link: %w", ctx.Err())
		case result := <-results:
			var ok bool
			if r, ok = result.Val.(*read); !ok {
				return links.Target{}, errors.New("a read gave no result")
			}
		}
		// A read that was already running when the request arrived may not
		// have seen a link created before it: its "not found" does not count
		// (AC-RED-09). Nor does what is too old to be served. The next read
		// starts after this one ended, so one more is enough.
		if r.sequence < arrival && (errors.Is(r.err, links.ErrNotFound) || c.now().Sub(r.started) >= cacheLifetime) {
			continue
		}
		if r.err == nil {
			r.stored.Do(func() { c.store(ctx, name, r.target, r.started.Add(cacheLifetime)) })
		}
		return r.target, r.err
	}
}

// read runs load for every request that waits for it. It does not end when the
// request that started it does, and has a limit of its own, so that nothing is
// left running.
func (c *Cache) read(ctx context.Context, load loader) (r *read) {
	r = &read{sequence: c.sequence.Add(1), started: c.now()}
	// singleflight would end the process on a panic here.
	defer func() {
		if recover() != nil {
			// The panic value is left out: it may hold the address.
			r.err = fmt.Errorf("the read of a link panicked:\n%s", debug.Stack())
		}
	}()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), resolveLimit)
	defer cancel()
	r.target, r.err = load(ctx)
	return r
}

// bounded is the context of one call to Redis. It ends at the limit of Redis or
// at that of the request, whichever comes first, but not when the client
// leaves, which would cost the connection and count as a failure of Redis.
func (c *Cache) bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline := time.Now().Add(c.timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	return context.WithDeadline(context.WithoutCancel(ctx), deadline)
}

func (c *Cache) lookup(ctx context.Context, name string) (links.Target, bool) {
	ctx, cancel := c.bounded(ctx)
	defer cancel()
	value, err := c.client.Get(ctx, name).Bytes()
	switch {
	case err == nil:
		// Redis removes an entry at its end by its own clock. This clock is
		// asked too, in case that one is behind.
		if target, end, ok := decodeEntry(value); ok && c.now().Before(end) {
			c.metrics.CacheHit()
			return target, true
		}
		c.metrics.CacheMiss()
	case errors.Is(err, redis.Nil), redis.HasErrorPrefix(err, "WRONGTYPE"):
		c.metrics.CacheMiss()
	default:
		c.metrics.CacheError()
	}
	return links.Target{}, false
}

// store writes the entry with an absolute end, so that a write that reaches
// Redis late, even after this side gave up, cannot make it last longer. The end
// comes from the wall clock of this process and Redis judges it by its own, so
// the two must agree: in the local environment they are the same clock.
func (c *Cache) store(ctx context.Context, name string, target links.Target, end time.Time) {
	if !c.now().Before(end) {
		return
	}
	ctx, cancel := c.bounded(ctx)
	defer cancel()
	// UnixMilli rounds down, never past the end.
	err := c.client.Do(ctx, "SET", name, encodeEntry(target, end), "PXAT", end.UnixMilli()).Err()
	if err != nil {
		c.metrics.CacheWriteFailed()
	}
}

// validKey and validAlias repeat the rules of the links module (AC-LNK-02,
// AC-ALI-02), which checks them again on a read. Here they keep addresses that
// cannot exist, of any length, away from Redis.
func validKey(key string) bool {
	return len(key) == 7 && all(key, isBase62)
}

func validAlias(alias string) bool {
	return len(alias) >= 3 && len(alias) <= 32 && all(alias, func(c byte) bool { return isBase62(c) || c == '-' })
}

// all reports whether every byte of s is allowed.
func all(s string, allowed func(byte) bool) bool {
	for i := range len(s) {
		if !allowed(s[i]) {
			return false
		}
	}
	return true
}

func isBase62(c byte) bool {
	return '0' <= c && c <= '9' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z'
}
