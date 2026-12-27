# ADR 0007: Distributed rate limit with a local fallback

**Status:** accepted on 2026-12-23 · **Decided by:** Mateus

## Context

Login, sign-up and recovery are targets for brute force and mass email. A valid account could also create links without limit.

## Decision

- 5 requests every 15 min per IP, on each authentication route.
- 20 link creation requests per hour per account.
- Counters in `redis-state`, with configurable values.
- The window slides: it always covers the last 15 min, or the last hour. Refused requests do not count.
- With `redis-state` down, each instance enforces the same values in memory.
- Refresh and logout are exempt, so people sharing an IP are not disconnected.
- The redirect has no limit.

## Alternatives

- **Allowing everything during an outage:** taking Redis down would become a way around the limit.
- **Blocking everything during an outage:** a Redis failure would prevent new logins.
- **Fixed window:** a single number for each counter, but it accepts twice the limit around the turn of a window.
- **Counting refused requests too:** would keep out whoever insists, and also a person who only tries again too early.
- **Limiting the redirect too:** cost on the hottest path, and the load generator, with a single IP, would be blocked.

## Consequences

- Two implementations of the same mechanism, covered by the same tests.
- During an outage, the effective limit can reach the configured value times the number of instances, and counts restart from zero. The counts in memory and in `redis-state` are never added up, so around an outage, or under a flood that exhausts the connections to it, one window can accept the configured value once more: 15 instead of 5 with two instances.
- During an outage, IPs and accounts share the counters that each instance holds in memory, 10,000 by default, and a full memory discards the oldest. Requests from many addresses can therefore clear the count of an account, or of another IP, which gets its limit again. This is accepted: it takes an outage and more than a thousand addresses, and gains little.
- People on the same network share the IP limit and can block each other.
- Automated tests set their own limits through configuration. No route or header bypasses them.

## When to revisit

If the IP limit gets in the way of legitimate use, or if redirect abuse appears.

## Measured

With `redis-state` paused, each request to a limited route took 51 to 55 ms, the call having a limit of 50 ms ([PR 42](https://github.com/mateusrlopez/URL-Shortener/pull/42)). The [failure tests](../../load/failures/README.md) confirmed that with `redis-state` down each instance enforces the limits on its own. How the limits affect use was not measured.

**When to revisit:** not observed: there are no users, and redirect abuse was not measured.
