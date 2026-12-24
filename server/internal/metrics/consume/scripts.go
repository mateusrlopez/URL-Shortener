package consume

import (
	goredis "github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/stream"
)

// None of the scripts declares flags, so redis-state also runs them past its
// memory limit, where what they do only frees it.

// ackScript acknowledges and deletes messages, at once, and returns how many of
// them were still in the stream. Its arguments are the group and the ids.
var ackScript = goredis.NewScript(`
local ids = {unpack(ARGV, 2)}
redis.call('XACK', KEYS[1], ARGV[1], unpack(ids))
redis.call('HDEL', KEYS[2], unpack(ids))
return redis.call('XDEL', KEYS[1], unpack(ids))
`)

// failScript counts one failed delivery of a message and, at the limit, drops
// it. It returns 1 if it dropped it. Its arguments are the group, the id and
// the limit.
var failScript = goredis.NewScript(`
if #redis.call('XRANGE', KEYS[1], ARGV[2], ARGV[2]) == 0 then return 0 end
if redis.call('HINCRBY', KEYS[2], ARGV[2], 1) < tonumber(ARGV[3]) then return 0 end
redis.call('XACK', KEYS[1], ARGV[1], ARGV[2])
redis.call('HDEL', KEYS[2], ARGV[2])
return redis.call('XDEL', KEYS[1], ARGV[2])
`)

// removeScript removes consumers that have nothing pending, since removing one
// forgets what it has. In one script, so that none gets a message in between.
// Its arguments are the group, the name of this consumer, whether to remove
// only that one, and otherwise the milliseconds another one has to be idle.
var removeScript = goredis.NewScript(`
for _, consumer in ipairs(redis.call('XINFO', 'CONSUMERS', KEYS[1], ARGV[1])) do
	local field = {}
	for i = 1, #consumer, 2 do field[consumer[i]] = consumer[i + 1] end
	local own = field.name == ARGV[2]
	local wanted
	if ARGV[3] == '1' then wanted = own else wanted = not own and field.idle >= tonumber(ARGV[4]) end
	if wanted and field.pending == 0 then
		redis.call('XGROUP', 'DELCONSUMER', KEYS[1], ARGV[1], field.name)
	end
end
return 0
`)

// ack acknowledges and deletes the messages, and returns how many this call
// removed, so that two consumers of one message count its end once.
func (c *Consumer) ack(ids []string) (int, error) {
	ctx, cancel := c.call()
	defer cancel()
	args := make([]any, 0, 1+len(ids))
	args = append(args, group)
	for _, id := range ids {
		args = append(args, id)
	}
	return ackScript.Run(ctx, c.client, []string{stream.Key, failuresKey}, args...).Int()
}

// fail counts a failed delivery, and reports how many messages that dropped.
func (c *Consumer) fail(id string) (int, error) {
	ctx, cancel := c.call()
	defer cancel()
	return failScript.Run(ctx, c.client, []string{stream.Key, failuresKey}, group, id, c.cfg.MaxDeliveries).Int()
}

// removeIdleConsumers removes the consumers of instances that are gone.
func (c *Consumer) removeIdleConsumers() error {
	ctx, cancel := c.call()
	defer cancel()
	idle := 2 * c.cfg.ClaimAfter
	return removeScript.Run(ctx, c.client, []string{stream.Key}, group, c.name, 0, idle.Milliseconds()).Err()
}

func (c *Consumer) removeSelf() error {
	ctx, cancel := c.call()
	defer cancel()
	return removeScript.Run(ctx, c.client, []string{stream.Key}, group, c.name, 1, 0).Err()
}
