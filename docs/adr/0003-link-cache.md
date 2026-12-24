# ADR 0003: Link cache and failure behavior

**Status:** accepted on 2026-12-23 · **Decided by:** Mateus

## Context

A deactivated link must stop within 5 s, and cached links must survive short database hiccups. The cache is therefore a requirement, not just an optimization.

## Decision

- Cache in `redis-cache`, with a 5 s lifetime counted from the start of the database read.
- **No explicit invalidation.** The lifetime is the only mechanism.
- Unknown addresses are not cached.
- Identical concurrent reads are merged with `singleflight`, from **golang.org/x/sync**.
- With Redis down, a circuit breaker diverts to PostgreSQL, and a concurrent read limit returns `503` for the excess. The breaker is our own code: its logic is small.
- With PostgreSQL down, the cache is valid until its 5 s end, then the response is `503`. Stale data is never served.

## Alternatives

- **Process memory:** faster and with no extra service. With a 5 s tolerance, it would also meet the requirements with several instances.
- **Memory and Redis:** both lifetimes would have to fit within the 5 s, with doubtful gains.
- **Deleting the entry on deactivation:** nearly immediate effect, but the lifetime would still be needed.
- **Serving stale data during an outage:** more available, but would break the 5 s limit.

## Consequences

- **Redis was chosen for the learning, not for being the simplest option.** Every redirect pays a network round trip, and losing the cache becomes a failure to handle.
- An owner who tests a link right after deactivating it may still see it work, and the interface warns about this.
- Rarely visited links barely benefit from the cache.
- Requests for invalid keys always reach the database.

## When to revisit

When comparing slices 11 and 12. If the Redis cache improves neither latency nor database load, an in-memory cache should be reconsidered.

Compared on 2026-12-24: in the realistic scenario, Redis cut database reads by 68% and left p99 unchanged within the variation between runs. Mateus decided to keep it.
