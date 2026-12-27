# ADR 0011: Testing, load and observability

**Status:** accepted on 2026-12-23 · **Decided by:** Mateus

## Context

Agents write both the code and the tests. An agent that misunderstands a requirement can write a test that confirms its own mistake.

## Decision

**Testing**
- Integration first, with real PostgreSQL and Redis through testcontainers.
- Unit tests only for pure logic, such as IP masking, validation and the circuit breaker.
- Few end-to-end tests, with Playwright, against the full environment. Each slice with screens brings one or two of its main flow, and the full journey comes at the end. Vitest for interface logic and components.
- Each test of a criterion cites its ID.
- The interface is linted with **ESLint**, and its components are tested with **Testing Library** on **jsdom**.

**Load**
- k6 in a container, with a constant arrival rate.
- The realistic scenario can fail the run. The single-link and no-repetition scenarios only produce a report.
- The no-repetition scenario walks through the 100,000 links in sequence. At 5,000/s, each one reappears after 20 s, when it is no longer cached.
- Runs on the reference machine, never in CI.

**Observability**
- Structured logs with slog, and `/metrics` on each instance. The load script reads and sums both.
- `/metrics` is reachable only inside the Compose network, with no port published on the host. The load script reads each instance from a container on that network.
- `/metrics` is served with `prometheus/client_golang`, and Go code is linted with `golangci-lint`, pinned in the `Makefile`.

## Alternatives

- **Unit tests with mocks:** faster, but miss SQL and Redis errors.
- **Acceptance tests approved before the code:** stronger verification, with more review per slice.
- **Vegeta or a custom generator:** less CPU, with more scripts to maintain.
- **Prometheus and Grafana:** would show how the load evolves, while competing for the same machine.

## Consequences

- The suite depends on Docker and is slower.
- CI also starts the full environment for the end-to-end tests, which makes it slower. In return, a slice that breaks an earlier screen is caught in its own PR.
- k6 competes with the system for CPU. The report records requests that never started, to tell the generator's limit from the system's.
- The laptop lowers its frequency as it heats up. Runs are only comparable on the same machine, plugged in and otherwise idle.
- Without history, it is hard to investigate something that happened mid-test.

## When to revisit

If k6 uses so much CPU that the target cannot be verified, or if missing history makes a failed run impossible to explain.

## Measured

- In the realistic scenario of the nine [full runs](../../load/results/) with events, k6 used 1.2 to 1.3 of the 8 threads on average, and the three runs of 2026-12-27 [met the target](../../load/README.md#state-of-the-target) with it. Each report counts the requests it could not start.
- Failed runs were traced from the `503` to the breaker and the read limit, but the cause of the long stall was never proven. Narrowing it down took a [short procedure](../../load/README.md#short-run-with-events-already-stored) of its own.
- The report does not record the compression of the container logs, which changes the result ([baseline](../../load/README.md#baseline-procedure)).

**When to revisit:** the first condition was not reached: the target was verified. The second was reached in part. Mateus kept the decision on 2026-12-27, without Prometheus and Grafana: the PostgreSQL log and a short procedure were enough to reach the target. If the stall comes back, a history of metrics is the first option to reconsider.
