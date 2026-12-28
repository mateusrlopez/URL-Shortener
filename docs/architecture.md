# Architecture

Describes **how** the system meets the [requirements](requirements.md). Reasons and alternatives are in the [ADRs](#decisions).

Values marked † are starting points to calibrate with measurements. Changing them does not need a new ADR.

## Overview

```mermaid
flowchart LR
    B[Browser] --> N[NGINX]
    N -->|app.localhost| W[React SPA]
    N -->|app.localhost/api<br/>s.localhost| S1[Go 1]
    N -->|app.localhost/api<br/>s.localhost| S2[Go 2]
    S1 & S2 --> RC[(redis-cache<br/>links)]
    S1 & S2 --> RS[(redis-state<br/>stream and limits)]
    S1 & S2 --> P[(PostgreSQL)]
    S1 & S2 --> M[Mailpit]
```

| Component | Role |
|---|---|
| **NGINX** | Serves the SPA and the error pages of its own, separates the domains, balances instances and sets the client IP |
| **Go** | Modular monolith. All instances are identical and also consume events |
| **PostgreSQL** | Source of truth |
| **redis-cache** | Link cache. Can lose everything. Evicts keys when memory runs out |
| **redis-state** | Event stream and rate limit counters. Never evicts keys (`noeviction`). Persists with an append-only file synced every second. Memory limit of 512 MB †: past it, writes fail as if it were down |
| **Mailpit** | Receives email in the local environment |

## Modules

```mermaid
flowchart TD
    redirect -->|resolves link| links
    redirect -->|records visit| metrics
    metrics -->|checks owner| links
    links -->|authenticated, verified account| identity
```

| Module | Responsibility | Tables |
|---|---|---|
| `identity` | Accounts, passwords, sessions, email | `users`, `sessions`, `refresh_tokens`, `email_tokens` |
| `links` | Creation, aliases, expiration, deactivation | `links`, `alias_claims` |
| `redirect` | Hot path: cache, circuit breaker, response | None |
| `metrics` | Buffer, stream, storage, retention, dashboard | `access_events`, `link_totals` |

**Boundary rules**

1. A module never reads or writes another module's table. It uses the owning module's Go API.
2. There are no foreign keys between tables of different modules.
3. Dependencies follow the arrows above, without cycles.
4. Interfaces exist only where there is more than one implementation or a module boundary, and are declared by the consumer.
5. `platform` holds infrastructure without business rules and imports no module.

## Repository layout

```text
api/openapi.yaml          contract, written by hand
server/
  cmd/server/             wiring and lifecycle
  internal/identity/      each module holds its queries.sql and generated code
  internal/links/
  internal/redirect/
  internal/metrics/
  internal/platform/      config, http, postgres, redis, rate limit, observability
  migrations/             goose SQL, with timestamped names
web/                      React SPA, see below
load/                     k6 scenarios and report
deploy/                   Compose, NGINX, blocklist
docs/
```

**Web app**

By type at the root, for what is shared, and by type again inside each feature:

```text
web/src/
  main.tsx
  app/                    application, routes and the registration of the features
  api/                    client, generated types, errors, query client
  assets/fonts/           the font and its license
  components/ui/          components of the design
  components/layout/      header and frame of the pages
  pages/                  pages that belong to no feature
  hooks/  utils/          shared hooks and functions
  styles/                 theme and global styles
  test/                   setup and helpers of the tests
  features/
    account/  links/  metrics/
      pages/  components/  hooks/  utils/
      index.ts            all that the rest of the application can use
```

1. Code starts in its feature. It moves to the root when something outside the feature needs it.
2. A feature uses another one, and `app/` uses any of them, only through its `index.ts`.
3. The shared directories import neither `features/` nor `app/`, and `app/` puts them together. The one exception is the `Feature` type of `app/`, which anyone can import.
4. A directory appears with its first file, never empty.
5. A test sits beside the file it tests.

## Flows

### Redirect

```mermaid
sequenceDiagram
    participant C as Client
    participant G as Go
    participant R as redis-cache
    participant P as PostgreSQL
    C->>G: GET /{key} or /a/{alias}
    G->>R: GET, short timeout
    alt cached
        R-->>G: link
    else missing, or circuit open
        G->>P: read, within the concurrency limit
        P-->>G: link
        G->>R: SET, with the remaining lifetime
    end
    G->>G: check expiration and deactivation
    G->>G: if 302, try to buffer the event, never waiting
    G-->>C: 302, 404, 410 or 503
```

- **Cache lifetime:** 5 s counted from the **start** of the database read. If the read took 1 s, 4 s remain. This satisfies AC-RED-07 without invalidation.
- **Cache content:** link ID, destination, expiration and deactivation times. Expiration is checked on every visit.
- **Cache keys:** separate prefixes for keys and aliases. Each link has a single address, so it takes a single entry.
- **Unknown addresses** are not cached.
- **Identical concurrent reads** within an instance are merged, so a popular link expiring from the cache does not cause a burst on the database.
- **Circuit breaker:** opens after 10 † consecutive `redis-cache` failures, of lookups or writes. After 1 s †, a single request probes it.
- **Concurrent read limit:** each instance runs at most 100 † database reads for redirects at a time, with or without the cache. The excess gets `503` at once. The limit is above the size of the pool, so that short waits for a connection do not become errors.

### Events

```mermaid
flowchart LR
    H[Redirect] -->|never blocks| Q[Buffer<br/>10,000 †]
    Q -->|batch: 500 or 100 ms †| S[Stream<br/>cap 100,000]
    S -->|batch: 1,000 or 500 ms †| K[Consumer]
    K -->|one transaction| E[(access_events)]
    K -->|same transaction| T[(link_totals)]
    Q -.->|full| D[Counted drop]
    S -.->|full or down| D
    K -.->|repeated failure| D
```

1. The redirect creates the event with a UUID and timestamp and tries to buffer it. If the buffer is full, the event is dropped and counted.
2. A script in `redis-state` checks the stream size and publishes the batch atomically. Anything over the cap is rejected and counted. Native trimming (`MAXLEN`) is not used, because it would hide drops. A call has 500 ms †, and a batch that fails is dropped and counted, not retried.
3. The consumer extracts referrer domain, browser, operating system and device. Browser and operating system are stored without their version. What the library reports as a bot has no device, because bot detection is out of scope.
4. In one transaction, it inserts the events, ignoring duplicates, and adds **only the inserted rows** to the totals. Totals are updated in link ID order to avoid deadlocks between consumers.
5. After the commit, it acknowledges and deletes the messages. Stream size therefore equals pending events.
6. Each instance runs one consumer †. Another one takes over the messages of one that crashed, 30 s † after their delivery. When a batch fails with the database available, it is split, so that one bad message does not take the others with it. After 5 † failed deliveries with the database available, a message is dropped and counted. Only a failure caused by the data of the message, or a crash while storing it, counts. After any other error, the message stays pending and is tried again. A message that cannot be read is dropped and counted at once. An event of a day that has no partition and will not get one, too old or more than 7 days ahead, is dropped and counted at once. If the missing partition should exist, the batch is retried, and those deliveries do not count toward the limit.

Referrer and user agent are truncated to 2,048 and 512 † characters.

### Authentication

- **Access token:** 15-minute JWT signed with HS256, carrying account and session. Validated without a database read. The secret is a required setting of at least 32 bytes.
- **Refresh token:** random value, stored as a hash and sent only to the authentication routes.
- **Refresh:** issues a new token and marks the previous one as used. If presented again within 10 s, the previous one yields another token for the same session. After that, the session is revoked.
- **Cookies:** `HttpOnly`, `Secure`, `SameSite=Lax`, host-only on `app.localhost` (no `Domain` attribute). They never reach `s.localhost`.
- **Requests from another origin:** refused by `http.CrossOriginProtection`, of the Go standard library. A request with neither `Origin` nor `Sec-Fetch-Site` does not come from a current browser, and passes.
- **Verified account:** read from the database when creating a link, never taken from the JWT.
- **Argon2id:** concurrent computations are limited, so logins do not take the redirect's CPU.
- **Sign-up with an existing email:** the response is the same, and neither the password nor the name changes. An unverified account gets a new verification link, and a verified one gets a notice that the account exists.
- **Name:** the emails greet the first name stored in the account, in the body and never in a header such as the subject. Changing the name is not an authentication route, so it has no rate limit. Names never appear in logs.
- **Sending email:** in the background, so the response time reveals nothing. A crash can lose an email, and the person asks for another.
- **Email links:** open an SPA page that confirms with `POST`, so an automatic preview does not consume the token. A new link cancels the earlier ones of that account with the same purpose, verification or recovery. Changing the password also cancels a recovery link already sent and not used.

### Rate limit

- **Sliding window:** a request is accepted if fewer than the limit were accepted in the 15 minutes, or the hour, before it. Refused requests do not count, and `Retry-After` says when the oldest one leaves the window.
- **Authentication routes:** counted by IP, the one NGINX sees, and separately for each route. A request that the limit accepts counts whatever its answer, so an invalid one counts too. Those from another origin, and a password change without a valid session, are refused before the limit and do not count.
- **Link creation:** counted by account. A request that the limit accepts counts whatever its answer here too, such as an invalid destination or an alias that is not available. Those from another origin or without a valid session are refused before the limit and do not count.
- **`redis-state` down:** a call has 50 ms †. If it fails, the instance counts that request in its own memory, which holds at most 10,000 † counters and discards the oldest one when full.

### Destinations

- A destination that could not be sent byte for byte in `Location` is refused at creation.
- To compare it with the shortener's own domains and with the blocklist, its host is converted to the form a browser uses. The stored destination does not change. See [ADR 0013](adr/0013-destination-checks.md).

### Aliases

`alias_claims` has one row per alias, with its current link and the time it becomes available:

| Situation | Available at |
|---|---|
| Active, no expiration | Never |
| Active, with expiration | Expiration + 90 days |
| Deactivated before expiring | Deactivation + 90 days |

Creation inserts the row, or takes over an existing one only if its date has passed, in a single atomic statement. No periodic task is needed. Until someone takes the alias, it keeps returning `410`.

## Data model

```mermaid
erDiagram
    users ||--o{ sessions : has
    sessions ||--o{ refresh_tokens : rotates
    users ||--o{ email_tokens : receives
    links ||--o| alias_claims : holds
    links ||..o{ access_events : "no FK"
    links ||..o| link_totals : "no FK"
```

| Table | Key points |
|---|---|
| `users` | Unique normalized email, first and last name, verification time. The accounts created before the names existed are "Unnamed Account" until their owner changes it |
| `sessions` | Start, last use, revocation |
| `refresh_tokens` | Unique hash, session, time of use |
| `email_tokens` | Hash, purpose, expiration, time of use |
| `links` | Nullable `key` and `alias`, with a constraint requiring **exactly one**. `key` is unique and case-sensitive. `alias` repeats across successive links. Also owner, destination, expiration, deactivation. Index: owner and ID, for the list |
| `alias_claims` | Lowercase alias as primary key. Resolves an alias to its current link |
| `access_events` | Partitioned by day (UTC). Primary key: event time and event ID. Index: link and time |
| `link_totals` | Total and last visit, permanent |

All timestamps use `timestamptz` in UTC. The IDs of users and links are UUID v7, generated by PostgreSQL.

**Partitions** are created 7 days ahead and dropped once all their content is over 30 days old. The routine runs at startup, every hour † and at midnight UTC, guarded by an advisory lock.

## PostgreSQL connections

Each instance has three pools. Their sum across instances must stay below the database limit.

| Pool | Use | Size † | Time limit † |
|---|---|---|---|
| Redirect | Resolving links | 10 | 500 ms |
| Management | Accounts, links, dashboard | 10 | 5 s |
| Events | Storage and retention | 4 | 10 s |

The time limit applies to each step: waiting for a connection, then each statement. If the server does not answer, the client gives up on a statement 250 ms after the limit.

A dashboard request also has a limit of 8 s † in total, below the 10 s after which NGINX takes the instance as failed.

## PostgreSQL settings

Set in `deploy/compose.yaml`, on top of the defaults of PostgreSQL. `fsync`, `full_page_writes` and `synchronous_commit` keep their defaults.

| Setting † | Value | Default | Reason | Cost |
|---|---|---|---|---|
| `autovacuum_vacuum_insert_threshold` | 200,000 | 1,000 | With the scale factor at 0, a table is vacuumed for new rows every 200,000 of them: under load, a small vacuum of the events each minute | It applies to every table: one that only grows gets no vacuum for new rows until it has 200,000 of them. A partition of a day with fewer events, and the last rows of any day, get none until the vacuum against wraparound (`autovacuum_freeze_max_age`, 200 million transactions). Their visibility map is not set, so index-only scans over them read the table. The effect on reads was not measured. Vacuums for updates and deletes do not change |
| `autovacuum_vacuum_insert_scale_factor` | 0 | 0.2 | The interval no longer grows with the table, nor does the work of one vacuum | As above |
| `shared_buffers` | 1 GB | 128 MB | The pages that a vacuum of the events reads are still in `shared_buffers` | Up to about 900 MB more memory. A checkpoint wrote about six times as many pages in the measurements, and after a crash there may be more to redo, within `max_wal_size` |

With the three, a stall of the redirect that came with millions of events stored did not come ([load/README.md](../load/README.md#known-limit)). They were **measured only together**: the first two alone, and the third alone, still stalled, in one run each. **The cause is not proven.** The evidence is two runs of 5 minutes of the realistic scenario and three consecutive full runs on 2026-12-27, which ended with about 14.85 million events stored.

## Failure behavior

| Failure | Redirect | Metrics | Management |
|---|---|---|---|
| `redis-cache` | PostgreSQL, `503` for the excess | Normal | Normal |
| `redis-state` | Normal | Drops and counts | Local limit per instance |
| PostgreSQL | Cache for up to 5 s, then `503` | Pile up in the stream up to the cap | Unavailable |
| One Go instance | The other takes over. NGINX sends a failed `GET` or `HEAD` through the instances once more, and keeps the failures of each domain apart, so that a slow management route never takes an instance from the redirects | Loses only its buffer | The other takes over. A `POST` in flight may get a `502` and is not retried |
| Mailpit | Normal | Normal | Account is created, email can be resent |

With both instances hanging, nobody takes over: NGINX marks both as failed, and a request may get `502` with no second attempt, until one answers again.

With PostgreSQL down, what needs the database fails, and what is answered before it stays the same: a logout without a session is `204` and invalid input is `4xx`.

`/healthz` says the process is alive. `/readyz` fails only during startup and shutdown: if it depended on the database, an outage would remove instances that can still answer from the cache.

## API

- The contract lives in `api/openapi.yaml` and is written before the implementation. Go and TypeScript types are generated from it.
- Prefix `/api/v1`, only on `app.localhost`. The `s.localhost` routes are not part of the contract.
- Errors use `application/problem+json` with a stable code for the interface.
- Lists use an opaque cursor.

## Observability

JSON logs with a request ID and without passwords, tokens, cookies or client IPs. `/metrics` is on an internal port of each instance and includes at least:

- Redirect latency and count by result
- Cache hits and misses, and circuit breaker state
- Reads refused by the concurrency limit
- Drops by location (`buffer`, `stream`, `consumer`) and reason
- Pending, stored and duplicate events
- Usage of each pool

## Configuration

All through environment variables, validated at startup. The blocklist is a file with one domain per line, read at startup, and a missing or invalid one prevents it. Ports and the Compose project name are configurable, so worktrees can run at the same time.

## Decisions

| ADR | Decision |
|---|---|
| [0001](adr/0001-modular-monolith.md) | Modular monolith by domain |
| [0002](adr/0002-multiple-instances.md) | Multiple instances and shared state |
| [0003](adr/0003-link-cache.md) | Link cache and failure behavior |
| [0004](adr/0004-event-pipeline.md) | Event pipeline with Redis Streams |
| [0005](adr/0005-event-model-privacy.md) | Event model, retention and privacy |
| [0006](adr/0006-authentication.md) | JWT and refresh token in cookies |
| [0007](adr/0007-rate-limit.md) | Distributed rate limit with a local fallback |
| [0008](adr/0008-keys-and-aliases.md) | Random keys, aliases and cooldown |
| [0009](adr/0009-data-access.md) | PostgreSQL with sqlc, pgx and goose |
| [0010](adr/0010-api-contract-frontend.md) | OpenAPI first and a React SPA |
| [0011](adr/0011-testing-load-observability.md) | Testing, load and observability |
| [0012](adr/0012-agent-workflow.md) | Agent workflow and integration |
| [0013](adr/0013-destination-checks.md) | Checks of a destination |
