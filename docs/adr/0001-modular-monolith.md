# ADR 0001: Modular monolith by domain

**Status:** accepted on 2026-12-23 · **Decided by:** Mateus

## Context

The system has two distinct workloads: a simple, very frequent redirect, and low-traffic management with heavy queries. The previous code was split by technical layer, which spread every change across several folders.

## Decision

A single Go binary with the modules `identity`, `links`, `redirect` and `metrics`. Each module owns its tables, and none accesses another's. Interfaces only where there is a real need.

## Alternatives

- **Two processes (redirect and management):** would isolate failures and let the redirect scale alone, but the database would become a contract between them.
- **Three processes, with an event consumer:** would also isolate storage, with one more unit to operate.
- **Microservices:** contract, consistency and operation costs that 5,000/s does not justify.
- **Hexagonal architecture in each module:** more files and mappings, even where there are few rules.

## Consequences

- Simple to run, test and refactor. Slices in different modules rarely conflict.
- Redirect, dashboard and consumers compete for the same CPU. The three connection pools and the Argon2id limit reduce the problem without removing it.
- Without foreign keys between modules, integrity across them depends on code.

## When to revisit

If measurements show the dashboard or consumers hurting the redirect's p99. The boundaries allow `redirect` to be extracted without rewriting the other modules.

## Measured

- In the nine [full runs](../../load/results/) with events, the consumers ran in the same processes as the redirect. p99 of the realistic scenario was 7.7 to 17.0 ms, under the 20 ms of the target, and every `302` was stored.
- What the consumers add to p99 was not isolated. In one run of slice 22, outside the load test, on a shared machine and before the review correction, while a full stream of 100,000 events was drained, redirect p99 was 23.5 ms, against 22.9 ms before ([PR 41](https://github.com/mateusrlopez/URL-Shortener/pull/41)).
- The dashboard is in no load run. In slice 51, with several dashboard requests at once and 20 redirects/s, every redirect got `302`, median under 5 ms, worst 40 ms ([PR 64](https://github.com/mateusrlopez/URL-Shortener/pull/64)).

**When to revisit:** not shown for the consumers. For the dashboard, not seen at 20 redirects/s, and not measured at the target rate.
