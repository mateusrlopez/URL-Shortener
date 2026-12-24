package ratelimit

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// take keeps under the key the times of the last accepted requests, at most as
// many as the limit, in microseconds, the oldest first. The request is accepted
// unless the limit-th newest is still in the window, which also holds after the
// limit was lowered. A script runs alone, so that the count and the record are
// one step.
//
// The first line makes Redis refuse the whole script when it is out of memory:
// a full redis-state is treated as one that is down, also for a request that
// would only be refused.
//
// KEYS[1] the counter. ARGV: the limit, the window in microseconds, and the time
// now in microseconds, or "" for the clock of Redis.
var takeScript = goredis.NewScript(`#!lua
local limit = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local now = tonumber(ARGV[3])
if not now then
	local time = redis.call('TIME')
	now = time[1] * 1000000 + time[2]
end
local oldest = redis.call('LINDEX', KEYS[1], -limit)
if oldest then
	local wait = oldest + window - now
	if wait > 0 then
		return wait
	end
end
redis.call('RPUSH', KEYS[1], string.format('%.0f', now))
redis.call('LTRIM', KEYS[1], -limit, -1)
redis.call('PEXPIRE', KEYS[1], math.ceil(window / 1000))
return 0
`)

type redisCounter struct {
	client *goredis.Client
	// now replaces the clock of Redis in tests.
	now func() time.Time
}

func (c *redisCounter) take(ctx context.Context, key string, rule Rule) (time.Duration, error) {
	now := any("")
	if c.now != nil {
		now = c.now().UnixMicro()
	}
	// Run sends the script again to a Redis that no longer has it, as after a
	// restart.
	wait, err := takeScript.Run(ctx, c.client, []string{key},
		rule.Limit, rule.Window.Microseconds(), now).Int64()
	return time.Duration(wait) * time.Microsecond, err
}

// cause says why a call failed, in words that are safe to log: the text of an
// error may hold the key or the address of Redis.
func cause(err error) string {
	var reply goredis.Error
	var network net.Error
	switch {
	case errors.As(err, &reply):
		// Only the code, such as OOM or LOADING.
		code, _, _ := strings.Cut(reply.Error(), " ")
		if code != "" && strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
			return "error reply " + code
		}
		return "error reply"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "time limit exceeded"
	case errors.Is(err, goredis.ErrPoolTimeout):
		return "connection pool timeout"
	case errors.As(err, &network), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "connection failed"
	}
	return "other error"
}
