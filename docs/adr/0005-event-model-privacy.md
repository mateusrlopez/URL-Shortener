# ADR 0005: Event model, retention and privacy

**Status:** accepted on 2026-12-23 · **Decided by:** Mateus

## Context

The dashboard shows a time series, referrers, agents and individual events. At the target rate, that is about 18 million events per hour of load.

## Decision

- One record per redirected `GET`, with raw referrer, user agent and IP.
- Referrer domain, browser, operating system and device are extracted on write and stored next to the raw data. Browser, operating system and device come from **medama-io/go-useragent**, which is maintained and returns a closed set of names. It reports the browser inside some apps, such as Instagram, as Safari.
- Daily UTC partitions, dropped whole after 30 days.
- Total and last visit live in their own permanent table, updated in the same transaction as the events.
- The API only returns masked IPs: last octet hidden for IPv4, first 48 bits for IPv6.

## Alternatives

- **Counters only, or totals per period:** far fewer writes, but no later analysis.
- **Reduced data, without IP:** less exposure, but no reprocessing.
- **Extracting on read:** lighter writes, with a slow dashboard precisely for popular links.
- **Batched `DELETE`:** exact 30-day cutoff, with heavy writes and VACUUM work.

## Consequences

- **A full IP is personal data under the LGPD and, with geolocation out of scope, only feeds its masked version.** This is acceptable in the lab. A deployment would need a legal basis, reduced collection and account deletion.
- An event can last up to 31 days.
- Previews and bots count as visits.
- Fixing the extraction means reprocessing events, which is only possible for the last 30 days.
- The chart and the total can differ, because they cover different periods. The interface must make this clear.

## When to revisit

Before any deployment, or if the dashboard exceeds its time limit on popular links.

## Measured

- In slices 51 and 52, a link with one million events was measured through NGINX ([PR 63](https://github.com/mateusrlopez/URL-Shortener/pull/63), [PR 64](https://github.com/mateusrlopez/URL-Shortener/pull/64)). The event list took 2 to 8 ms after the first request. The rankings ran on a free machine of 4 cores and 8 threads, with the default settings of PostgreSQL.
- With about 500 referrer domains, no `503`, up to 10 pages at once. With about 100,000, one page at a time took under 2 s, but `503` went to 111 of 150 and 196 of 240 requests of the rankings at 10 at once, to 12 of 30 pages at 5 at once and to 59 of 60 pages at 10 at once.
- About storage: an event takes about 220 bytes with its indexes, and a full run stores about 1.1 GB ([load test](../../load/README.md#events)).

**When to revisit:** there is no deployment. The dashboard exceeded its time limit in a test, only with about 100,000 distinct domains on one link and several requests at once. Mateus accepted it on 2026-12-25: stored counts would not have fixed that case and would about double the cost of each batch, as estimated.
