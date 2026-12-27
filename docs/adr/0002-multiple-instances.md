# ADR 0002: Multiple instances and shared state

**Status:** accepted on 2026-12-23 · **Decided by:** Mateus

## Context

The number of instances determines where cache, sessions and limits can live. Horizontal scaling is one of the lab's themes.

## Decision

Two or more identical instances behind NGINX from the start, verified by tests. All state that affects correctness lives outside the process.

Shared state uses **two Redis instances**, because their needs are opposite:

- `redis-cache` can lose data and evicts keys when memory runs out
- `redis-state` holds the stream and the limits, and never evicts keys

## Alternatives

- **One instance:** in-memory state would be sufficient and correct, but would not exercise horizontal scaling.
- **One instance, "ready for more":** the readiness would be untested.
- **A single Redis:** fewer resources, but one failure would affect cache, events and limits.

## Consequences

- **On a single machine, two instances do not add capacity.** They test shared state and tolerance to losing a process.
- Migrations run as a separate step, before the instances. Periodic tasks use an advisory lock.
- There are more failure combinations to test, described in the [architecture](../architecture.md#failure-behavior).
- PostgreSQL, NGINX and each Redis remain single points of failure.

## When to revisit

If container overhead prevents the load test from running on the reference machine.

## Measured

- In the [realistic scenario](../../load/README.md#state-of-the-target) of the three runs of 2026-12-27, each instance took half of the requests, and the machine used 4.3 to 4.4 of its 8 threads on average: k6 1.2, the two instances about 1.0 together, the Docker daemon and shims 0.5.
- The [failure tests](../../load/failures/README.md) confirmed the shared limits and the loss of one instance.

**When to revisit:** not reached: the load test runs on the reference machine and met its target.
