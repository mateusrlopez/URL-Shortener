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

- Nothing was measured about the time of the dashboard on popular links.
- About storage only: an event takes about 220 bytes with its indexes, and a full run stores about 1.1 GB ([load test](../../load/README.md#events)).

**When to revisit:** there is no deployment, and the dashboard condition was not measured.
