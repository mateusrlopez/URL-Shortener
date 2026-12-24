# ADR 0004: Event pipeline with Redis Streams

**Status:** accepted on 2026-12-23 · **Decided by:** Mateus

## Context

At 5,000 visits per second, storing each event during the redirect would hurt latency. Metrics are best effort, with at most 2 s of delay and every drop counted.

## Decision

A bounded in-memory buffer, batched publishing to Redis Streams, and batch consumers writing to PostgreSQL.

- The Go client for both Redis instances is **go-redis**.
- The redirect never waits for the event.
- The stream is capped at 100,000 events, about 20 s at the target rate. At the cap, new events are rejected and counted.
- Delivery is at least once. The event ID, and totals that only add inserted rows, prevent double counting.
- In the realistic load scenario, at most 1% of events may be dropped.

## Alternatives

- **Only the in-memory buffer, writing straight to the database:** would meet the requirements, with no extra network hop or duplicates.
- **Dedicated broker:** stronger guarantees than needed and one more service on the same machine.
- **Publishing before responding:** would remove the buffer, but a slow Redis would delay every redirect.
- **Native stream trimming:** would keep recent events, but make the drop count inaccurate.

## Consequences

- **The stream provides more than "best effort" requires.** The justification is studying consumer groups, idempotency and message recovery.
- Published events survive losing an instance. Buffered ones do not, and a crash also loses the count of those drops. The load test compares from the outside and reveals the difference.
- If a publish times out without a reply, an event may be counted as dropped and still be stored.
- If the consumer drops a message and the reply of `redis-state` is lost, or the instance dies at that moment, that drop is not counted.
- There are three possible drop locations, measured separately.

## When to revisit

If consumers cannot keep up with 5,000 events/s, or if Redis Streams turns out to offer nothing the in-memory buffer would not.
