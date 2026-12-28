# Implementation plan

Small slices, each fitting in one PR and leaving `master` working. Criteria are in [requirements.md](requirements.md), the architecture is in [architecture.md](architecture.md), and the look of the web app is in [design.md](design.md).

## How to run a slice

1. Confirm that every dependency is merged into `master`.
2. Create the worktree and the branch `slice/NN-short-name`.
3. If the slice builds a new screen or changes the layout of one, Mateus approves its mockups before the implementer starts (see [AGENTS.md](../AGENTS.md)).
4. The implementer delivers code, tests citing the `AC` IDs, and a passing `make check`.
5. A different agent reviews the PR against the criteria and the module boundaries.
6. Mateus approves and merges. The PR itself checks off the slice below.

**Conflict rules**

- At most three worktrees at a time, each with its own ports and Compose project name.
- `api/openapi.yaml` only changes in its own slice, approved by Mateus. If a slice needs a change, it stops and asks.
- Each slice changes only the paths it owns, plus its one-line registration in `server/cmd/server/`.
- Merged migrations are never edited.
- After a rebase, generated code is regenerated, never merged by hand.
- The load test runs alone on the machine.

**Complete and partial criteria:** when a criterion appears in more than one slice, the last one must verify it in full.

## Order

```mermaid
flowchart LR
    F[0 Foundation] --> A[A Redirect]
    F --> C[C Identity]
    F --> W[F Web]
    A --> B[B Events]
    A --> D[D Links]
    C --> D
    B --> E[E Dashboard API]
    D --> E
    E --> W
    W --> G[G Closing]
```

The graph is a summary. The dependencies in each slice are what counts.

## Phase 0: Foundation

Almost entirely sequential. No parallel work before slice 04 is approved.

- [x] **00 · Tag and cleanup**
  - Goal: tag the current state as `v1-legacy`, then remove the old code. Keep `docs/`, `AGENTS.md` and `CLAUDE.md`.
  - Depends on: nothing
  - Owns: entire repository
  - Verify: the tag points to the old code, and only documents and Git files remain. Pushing the tag needs Mateus's approval.
- [x] **01 · Minimal server**
  - Goal: validated configuration, JSON logs, `/healthz`, `/readyz`, `/metrics` on an internal port, graceful shutdown, and a Makefile with `check` and `test`.
  - Depends on: 00
  - Owns: `server/`, `Makefile`
  - Criteria: AC-OPS-07, AC-OPS-08 (partial)
  - Verify: invalid configuration prevents startup, and an in-flight request finishes during shutdown.
- [x] **02 · Local environment**
  - Goal: Compose with NGINX, two Go instances, PostgreSQL, both Redis instances, Mailpit and the migration step. Includes an initial migration with no effect, which proves that the step runs, and a minimal static page on `app.localhost`, replaced in slice 05.
  - Depends on: 01
  - Owns: `deploy/`, `server/migrations/`, `Makefile` (`up` and `down`)
  - Criteria: AC-OPS-09 (partial), AC-OPS-10, AC-OPS-08 (`/metrics` not exposed)
  - Verify: `make up` from a clean clone, both domains respond, and both instances receive traffic.
- [x] **03 · CI**
  - Goal: GitHub Actions with lint, tests, build and a check that generated code is current.
  - Depends on: 01
  - Owns: `.github/`
  - Verify: a PR with a broken test and another with outdated generated code both fail.
- [x] **04 · API contract** (approved by Mateus before any code uses it)
  - Goal: `openapi.yaml` covering accounts, links and dashboard, with errors and pagination, plus Go and TypeScript generation.
  - Depends on: 01
  - Owns: `api/`, generation configuration, the generated code step and the Node setup of the workflow in `.github/`, the `generate` target of the `Makefile`, `web/package.json`, `web/package-lock.json`, `web/.gitignore`, the generated types in `web/src/api/`, the generated Go code in `server/internal/identity/`, `server/internal/links/` and `server/internal/metrics/`, `server/internal/platform/problem/`, and `server/go.mod` and `server/go.sum` for what the generated code needs
  - Verify: `make generate` leaves no diff, and every API criterion has a matching operation. The CI step becomes unconditional, so a missing `generate` target fails CI.
- [x] **05 · Minimal web app**
  - Goal: React with routes, layout, generated API client, error handling and test setup.
  - Depends on: 02, 04
  - Owns: `web/`, what serving it needs in `deploy/` and `.dockerignore`, the web checks in the `Makefile` and in `.github/`, and the tools it adds to ADRs 0010 and 0011
  - Criteria: AC-WEB-05
  - Verify: reloading an internal route through NGINX works.
- [x] **06 · Integration test base**
  - Goal: helpers for PostgreSQL and Redis with testcontainers, migrations applied, and isolation between tests.
  - Depends on: 02
  - Owns: `server/internal/platform/testkit/`, `server/go.mod` and `server/go.sum` for what the testkit needs, the `go test` line of the `test` target of the `Makefile`, one sentence in [ADR 0004](adr/0004-event-pipeline.md) and one in [ADR 0009](adr/0009-data-access.md)
  - Verify: two test packages run in parallel without interfering, locally and in CI.
- [x] **07 · Data access base**
  - Goal: what every module needs to use PostgreSQL: sqlc in `make generate`, with one configuration file per module, the redirect and management connection pools with their size and time limits, and the database settings.
  - Depends on: 04, 06
  - Owns: `server/internal/platform/postgres/`, `server/internal/platform/config/`, `server/cmd/server/`, the `generate` target of the `Makefile`, the server variables in `deploy/compose.yaml`, and `server/go.mod` and `server/go.sum` for what the pools need
  - Verify: a missing or invalid database setting prevents startup without showing its value, a query over the time limit of its pool is canceled, and outdated sqlc code fails CI.

## Phase A: Redirect

Sequential. Can run in parallel with phase C.

- [x] **10 · Redirect from the database**
  - Goal: `links` and `alias_claims` tables, link resolution, `302`, `404` and `410` responses, and a seed command for 100,000 links.
  - Depends on: 06, 07
  - Owns: `server/internal/links/` (reads and schema), `server/internal/redirect/`, its migration in `server/migrations/`, `server/cmd/seed/`, the seed binary in `deploy/Dockerfile`, and the `seed` target of the `Makefile`
  - Criteria: AC-RED-01 to AC-RED-06, AC-RED-08, AC-RED-10
  - Verify: integration tests for each state, and an indexed query plan with 100,000 links.
- [x] **11 · Load and baseline**
  - Goal: the three k6 scenarios and the report, run against the version without a cache. Usage of each PostgreSQL pool in `/metrics`, to read the baseline.
  - Depends on: 10
  - Owns: `load/`, and the pool metrics in `server/internal/platform/observability/` and `server/cmd/server/`
  - Criteria: AC-LOD-04, AC-LOD-05 (partial)
  - Verify: `make load` produces the report, and the baseline is saved in `load/results/`. Missing the target does not block this slice.
- [x] **12 · Link cache**
  - Goal: cache in `redis-cache` with a 5 s lifetime and merged identical reads.
  - Depends on: 11
  - Owns: `server/internal/redirect/`, `server/internal/platform/redis/`, the `redis-cache` settings in `server/internal/platform/config/` and `deploy/compose.yaml`, the cache metrics in `server/internal/platform/observability/`, the wiring in `server/cmd/server/`, `server/go.mod` and `server/go.sum` for `golang.org/x/sync`, and `load/` for the cache hit rate and the comparison with the baseline
  - Criteria: AC-RED-07, AC-RED-08, AC-RED-09, AC-OPS-03, AC-OPS-08 (partial), AC-LOD-05 (partial)
  - Verify: a slow database read does not extend the 5 s, and the report compares with the baseline (see [ADR 0003](adr/0003-link-cache.md)).
- [x] **13 · Circuit breaker and read limit**
  - Goal: continue without `redis-cache`, with controlled degradation.
  - Depends on: 12
  - Owns: `server/internal/redirect/`, the breaker and read limit settings in `server/internal/platform/config/` and `deploy/compose.yaml`, their metrics in `server/internal/platform/observability/`, and the wiring in `server/cmd/server/`
  - Criteria: AC-OPS-01, AC-OPS-02, AC-OPS-08 (partial)
  - Verify: stop and restart Redis under load, with no restart of the server.

- [x] **14 · Failures apart by domain**
  - Goal: NGINX keeps one list of healthy instances for `app.localhost` and another for `s.localhost`, so that a slow management route never affects redirects.
  - Depends on: 13, 50
  - Owns: `deploy/nginx/nginx.conf`, and its check in `deploy/smoke/`
  - Criteria: AC-OPS-06, AC-DSH-06
  - Verify: with management requests past the time limit of NGINX on both instances, no redirect fails, and losing one instance still interrupts neither domain.

## Phase B: Events

20 and 21 can run in parallel, using the event format defined in the architecture.

- [x] **20 · Idempotent event storage**
  - Goal: partitioned table, totals, attribute extraction and batch insertion. Startup creates the partitions it needs.
  - Depends on: 10
  - Owns: `server/internal/metrics/store/`, its migration in `server/migrations/`, the sqlc configuration of the module and the `generate` target of the `Makefile` for it, the events pool in `server/internal/platform/config/` and `deploy/compose.yaml`, the wiring in `server/cmd/server/`, and `server/go.mod` and `server/go.sum` for `medama-io/go-useragent`
  - Criteria: AC-EVT-02, AC-EVT-05 (partial), AC-OPS-09 (partial)
  - Verify: the same batch, inserted twice and concurrently, adds to the total once and causes no deadlock.
- [x] **21 · Buffer and publishing**
  - Goal: capture on redirect, bounded buffer, and capped batch publishing.
  - Depends on: 13
  - Owns: `server/internal/metrics/ingest/`, `server/internal/metrics/stream/` for the format of a message, both written and read there so that slice 22 uses the same code, the capture point in `server/internal/redirect/`, the `redis-state`, buffer and batch settings in `server/internal/platform/config/` and `deploy/compose.yaml`, the memory limit of `redis-state` in `deploy/compose.yaml`, the event metrics in `server/internal/platform/observability/`, the wiring in `server/cmd/server/`, and the new required setting in the test of `server/cmd/seed/`
  - Criteria: AC-EVT-01, AC-EVT-03, AC-EVT-06 (partial), AC-EVT-07, AC-OPS-04, AC-OPS-07, AC-OPS-08 (partial)
  - Verify: with the stream full or `redis-state` stopped, redirects stay normal and the drop count is exact.
- [x] **22 · Consumers**
  - Goal: consumer group, acknowledgment after commit, recovery of abandoned messages, and dropping of messages that always fail.
  - Depends on: 20, 21
  - Owns: `server/internal/metrics/consume/`, the pending events in `server/internal/metrics/ingest/`, whose count moves to the consumers, the consumer settings in `server/internal/platform/config/` and `deploy/compose.yaml`, the event metrics in `server/internal/platform/observability/`, and the wiring in `server/cmd/server/`
  - Criteria: AC-EVT-04, AC-EVT-05, AC-EVT-06, AC-EVT-08, AC-OPS-08 (partial)
  - Verify: kill an instance mid-batch and compare events published with events stored.
- [x] **23 · Partitions and retention**
  - Goal: periodic creation and removal of partitions, guarded by an advisory lock.
  - Depends on: 20
  - Owns: `server/internal/metrics/retention/`, the partitions in `server/internal/metrics/store/`, whose lock and names the removal shares, the interval in `server/internal/platform/config/`, the wiring in `server/cmd/server/`, and the package comment of `server/internal/platform/postgres/` on where a module keeps its sqlc configuration
  - Criteria: AC-EVT-09, AC-EVT-10, AC-OPS-09
  - Verify: with a controlled clock and two concurrent runs, only expired partitions go away and totals stay.
- [x] **24 · Load with events**
  - Goal: run the acceptance test with the full pipeline and calibrate the † values.
  - Depends on: 22, 23
  - Owns: `load/`, default configuration values
  - Criteria: AC-LOD-01 (partial), AC-LOD-02 (partial), AC-LOD-03, AC-LOD-05, AC-OPS-08
  - Verify: three consecutive approved runs. If the target is missed, report the bottleneck to Mateus instead of changing the architecture.
  - Result: every event was stored, and the † values stay. Three consecutive approved runs were not reached in three attempts: the first run of each passed, and the second had 0.105% to 0.118% of failures, from short stalls. Slice 25 takes over the stall, and slice 72 the three runs. See [Known limit](../load/README.md#known-limit).
- [x] **25 · Long stall under load** (runs between 24 and 71)
  - Goal: find a short way to reproduce the long stall that slice 24 left open, starting with millions of events already stored, and remove it with the checkpoint, autovacuum or memory settings of PostgreSQL.
  - Depends on: 24
  - Owns: `load/`, the settings of PostgreSQL in `deploy/compose.yaml`, their values in [architecture.md](architecture.md), and `server/internal/platform/testkit/drift_test.go`, which expects them
  - Criteria: AC-LOD-01 (partial), AC-LOD-02 (partial)
  - Verify: the stall comes with the present settings, and does not come with the ones Mateus approves, in two repetitions of the same procedure. The three consecutive runs stay in slice 72. If no setting removes it, report to Mateus instead of changing the architecture.
  - Result: a short run with 4,950,000 events stored brought the stall in five of five runs, and with `shared_buffers` 1 GB and a small autovacuum every 200,000 new rows it did not come in two of two, of 5 minutes each and up to 6.6 million rows. The cause is not proven. See [Known limit](../load/README.md#known-limit).

## Phase C: Identity

Sequential. Can run in parallel with phases A and B.

- [x] **30 · Sign-up and verification**
  - Goal: accounts, Argon2id with limited concurrency, verification email and resend.
  - Depends on: 04, 06, 07
  - Owns: `server/internal/identity/`, its migration in `server/migrations/`, the email and public address settings in `server/internal/platform/config/` and `deploy/compose.yaml`, the validation of `DATABASE_URL`, reduced to the URL form, `server/go.mod` and `server/go.sum` for Argon2id, and one sentence in [ADR 0006](adr/0006-authentication.md) naming the library
  - Criteria: AC-AUT-01, AC-AUT-02, AC-AUT-03 (partial), AC-AUT-13 (partial)
  - Verify: the link arrives in Mailpit, works once and expires.
- [x] **31 · Login and sessions**
  - Goal: login, refresh with rotation, logout, authentication middleware and CSRF protection.
  - Depends on: 30
  - Owns: `server/internal/identity/`, its migration in `server/migrations/`, the JWT secret in `server/internal/platform/config/` and `deploy/compose.yaml`, the wiring in `server/cmd/server/`, the new required setting in the test of `server/cmd/seed/`, and `server/go.mod` and `server/go.sum` for `golang-jwt/jwt`
  - Criteria: AC-AUT-04 to AC-AUT-08, AC-AUT-12, AC-AUT-14, AC-AUT-15
  - Verify: two concurrent refreshes work, late reuse ends the session, and the session works on both instances.
- [x] **32 · Password recovery and change**
  - Goal: recovery by email, change with the current password, and revocation of every session.
  - Depends on: 31
  - Owns: `server/internal/identity/`
  - Criteria: AC-AUT-03, AC-AUT-09, AC-AUT-10, AC-AUT-11, AC-AUT-13
  - Verify: old refresh tokens stop working after both flows, and logs contain no secrets.
- [x] **33 · Rate limit**
  - Goal: Redis limiter with a local fallback, applied to the authentication routes.
  - Depends on: 32
  - Owns: `server/internal/platform/ratelimit/`, the limited routes in `server/internal/identity/`, the limits and their settings in `server/internal/platform/config/` and `deploy/compose.yaml`, and the wiring in `server/cmd/server/`
  - Criteria: AC-LIM-01, AC-LIM-03, AC-LIM-04, AC-LIM-05, AC-OPS-05 (partial)
  - Verify: the same test suite passes on both implementations, and the limit holds across two instances.
- [x] **34 · Account name** (runs between 70 and 24)
  - Goal: first and last name at sign-up, in the account, in the header and in the emails, and their change in `/account`. The change of the contract and the mockups are approved by Mateus before the code.
  - Depends on: 33, 60, 70
  - Owns: the sign-up, the account and the name change in `api/openapi.yaml` and the code generated from it, `server/internal/identity/`, its migration in `server/migrations/`, the sign-ups in the tests of `server/cmd/server/`, `web/src/features/account/`, `web/src/app/` for the header, the shared directories of `web/src/` for what these screens add to them, the accounts in the tests of the other web features, and `web/e2e/` for the sign-ups and the name
  - Criteria: AC-AUT-01, AC-AUT-15, AC-AUT-16, AC-AUT-17, AC-AUT-18, AC-WEB-01, AC-WEB-07
  - Verify: the migration runs on a database with accounts, signing up again with an existing email changes no name, a refused character gives the same error in the form and in the API, no log has a name, and the header is right at both widths for names of 18, 19, 24 and 25 characters.

## Phase D: Links

- [x] **40 · Create links**
  - Goal: creation with a random key, destination validation, blocklist and expiration. Until slice 41, a request with an alias is refused with `422`, and never gets a key instead.
  - Depends on: 10, 31
  - Owns: `server/internal/links/`, `deploy/blocklist.txt`, the short address and the blocklist file in `server/internal/platform/config/` and `deploy/compose.yaml`, the `up` target of the `Makefile` for restarting the instances when the blocklist changes, the wiring in `server/cmd/server/`, the new required settings in the test of `server/cmd/seed/`, and `server/go.mod` and `server/go.sum` for `golang.org/x/net/idna`
  - Criteria: AC-LNK-01 to AC-LNK-08
  - Verify: a forced collision is resolved, and variations in case, port, subdomain, final dot and letters outside ASCII do not bypass the blocklist.
- [x] **41 · Aliases**
  - Goal: creation with an alias instead of a key, and a 90-day cooldown.
  - Depends on: 40
  - Owns: `server/internal/links/`
  - Criteria: AC-ALI-01 to AC-ALI-05, AC-RED-02, AC-LNK-02
  - Verify: 50 concurrent requests for one alias yield exactly one success, for both new and released aliases.
- [x] **42 · List and deactivate**
  - Goal: paginated list, details, deactivation and ownership check.
  - Depends on: 41
  - Owns: `server/internal/links/`, and its migration in `server/migrations/` for the index of the list
  - Criteria: AC-LNK-09 to AC-LNK-12, AC-ALI-04, AC-RED-06, AC-RED-07
  - Verify: another account gets `404` on every route, deactivation starts the alias cooldown, and a page of the list uses an index with 100,000 links.
- [x] **43 · Creation limit**
  - Goal: apply the per-account limit.
  - Depends on: 33, 40
  - Owns: the limited route in `server/internal/links/`, the limit and its settings in `server/internal/platform/config/` and `deploy/compose.yaml`, and the wiring in `server/cmd/server/`
  - Criteria: AC-LIM-02, AC-OPS-05
  - Verify: the limit follows the account, not the IP, and still applies with `redis-state` stopped.

- [x] **44 · Deactivation date**
  - Goal: the API returns when a link was deactivated, and the list and the page of the link show it. The change of the contract is approved by Mateus before the code.
  - Depends on: 42, 61
  - Owns: the `Link` schema in `api/openapi.yaml` and the code generated from it, `server/internal/links/`, `web/src/features/links/`, and the sentences on the dates of a link in `docs/design.md`
  - Criteria: AC-LNK-11
  - Verify: the date is that of the first deactivation, creation, list and details agree, and a link that is not deactivated has none.

## Phase E: Dashboard API

Slice 50 goes first, with what the three share. Then 51 and 52 can run in parallel, each in its own files.

- [x] **50 · Summary and time series**
  - Goal: total, last visit, and series by hour or day.
  - Depends on: 22, 42
  - Owns: `server/internal/metrics/summary/`, the files directly in `server/internal/metrics/` for what the three slices share, such as the session, the owner check and the errors, `server/internal/links/` only for the read that tells whether a link belongs to an account, and the wiring in `server/cmd/server/`
  - Criteria: AC-DSH-01, AC-DSH-02, AC-DSH-06, AC-ALI-06
  - Verify: empty periods appear as zero, and a query over the time limit returns `503`.
- [x] **51 · Referrers and agents**
  - Goal: rankings of domains, browsers, operating systems and devices.
  - Depends on: 22, 42, 50
  - Owns: `server/internal/metrics/breakdown/`
  - Criteria: AC-DSH-03, AC-DSH-06
  - Verify: response time measured with one million events on a single link.
- [x] **52 · Event list**
  - Goal: cursor-paginated list with masked IPs.
  - Depends on: 22, 42, 50
  - Owns: `server/internal/metrics/eventlist/`
  - Criteria: AC-DSH-04, AC-DSH-05
  - Verify: no repeated or skipped rows with new events and equal timestamps, and no response contains a full IP.

## Phase F: Web

Can start from the contract, using simulated responses. Merging requires the real API.

- [x] **59 · Visual base**
  - Goal: the theme, the font, the shared components and the layout defined in [design.md](design.md), with its provisional values settled by Mateus.
  - Depends on: 05
  - Owns: `web/src/ui/`, the provisional values in `docs/design.md`, `web/src/index.css`, the font and its license in `web/`, `web/index.html`, and `web/src/app/` for the look of the layout and of the existing pages
  - Criteria: AC-WEB-06 (partial)
  - Verify: each component works by keyboard and at 360 px, and the existing pages follow every quality rule of the design.
- [x] **58 · Web structure** (runs between 59 and 60)
  - Goal: move what exists in `web/src/` to the [layout of the web app](architecture.md#repository-layout), with no change in behavior or look.
  - Depends on: 59
  - Owns: `web/src/`, and the paths to it in the configuration of the web tools in `web/`
  - Verify: every rule of the layout holds, the tests pass with only their imports changed, and the existing pages look the same as before.
- [x] **60 · Accounts**
  - Goal: every account screen and automatic session refresh, the changes to the shared components that the [design](design.md) asks for, with the setup of the end-to-end tests and the first one or two, of the main account flow.
  - Depends on: 32, 58
  - Owns: `web/src/features/account/`, the shared directories of `web/src/` for the components, the theme, the header, the existing pages and what the account screens share, `web/src/app/` for what the header shows by session and for leading to the login without one, and for the end-to-end tests: `web/e2e/`, Playwright in `web/package.json` and `web/package-lock.json`, its configuration and what the other web tools need to know about it in `web/`, the `e2e` target of the `Makefile` with its line in `AGENTS.md`, and their job in `.github/`, and what its review decided in `docs/design.md`
  - Criteria: AC-WEB-01, AC-WEB-06 (partial)
  - Verify: every flow against the real API, including two open tabs. The end-to-end tests run in CI against the full environment, and a broken account screen fails them.
- [x] **61 · Links**
  - Goal: create, copy, list and deactivate, with one or two end-to-end tests of the main flow.
  - Depends on: 42, 60
  - Owns: `web/src/features/links/`, the shared directories of `web/src/` for what its screens add to them, `web/src/features/account/` only to move to those directories what both use, such as the form and the resend of the verification email, with no change in behavior, `web/src/app/` and `web/src/pages/` for replacing the home page with the links, and its tests in `web/e2e/`
  - Criteria: AC-WEB-02, AC-WEB-03, AC-WEB-06 (partial)
  - Verify: `409`, `429` and validation errors show clear messages.
- [x] **62 · Metrics**
  - Goal: summary, chart, rankings and event list, with one or two end-to-end tests of the main flow.
  - Depends on: 50, 51, 52, 61
  - Owns: `web/src/features/metrics/`, the shared directories of `web/src/` for what its screens add to them, its tests in `web/e2e/`, and `web/package.json` and `web/package-lock.json` for Recharts only
  - Criteria: AC-WEB-04, AC-WEB-06
  - Verify: link with no visits, link with many visits, and a clear distinction between the total and the last 30 days.

## Phase G: Closing

- [x] **70 · End-to-end tests**
  - Goal: the full journey, from sign-up to a visit appearing on the dashboard, and the recovery flow, on the Playwright setup of slice 60.
  - Depends on: 43, 62
  - Owns: `web/e2e/`
  - Criteria: AC-WEB-01, AC-WEB-02, AC-WEB-04, AC-EVT-04
  - Verify: runs in CI against the full environment.
- [x] **71 · Failure tests**
  - Goal: one script that stops each component in turn and checks the failure table.
  - Depends on: 25, 34, 70
  - Owns: `load/failures/`. For the decisions of 2026-12-26 only, also: the test and `failures` targets of the `Makefile`, the commands of `AGENTS.md`, the comment on a skipped instance in `deploy/nginx/nginx.conf` and the text below the failure table of `docs/architecture.md`
  - Criteria: AC-OPS-01 to AC-OPS-06
  - Verify: every row of the [failure table](architecture.md#failure-behavior) is confirmed.
  - Result: every cell was confirmed, 46 of 46 checks in three consecutive runs of 164 to 172 s. Under about 500 requests/s, no event was lost with an instance stopped, and 8 or 9 with one killed, within what its buffer holds. The cap of 100,000 pending events was not reached. See [Failure tests](../load/failures/README.md).
- [x] **72 · Final load and README**
  - Goal: repeat the acceptance test on the finished system, write the README, and record what the measurements say about each ADR.
  - Depends on: 71
  - Owns: `README.md`, `load/results/`, the state of the target in `load/README.md`, and, by the decision of 2026-12-27, the "Measured" sections of the [ADRs](adr/), only those, and the last sentence of "PostgreSQL settings" in [architecture.md](architecture.md#postgresql-settings)
  - Criteria: AC-LOD-01 to AC-LOD-05, AC-OPS-10
  - Verify: three consecutive approved runs, and a clean clone started by following only the README.
  - Result: AC-LOD-01 to AC-LOD-03 were met in three consecutive full runs on one commit and one set of volumes, with p99 of 7.7 to 9.0 ms in the realistic scenario and every `302` stored, and a clean clone started by following the README. The cause of the former stall is still not proven. See [State of the target](../load/README.md#state-of-the-target) and the "Measured" section of each ADR.
- [x] **73 · Error pages**
  - Goal: every error page that a person can open has the look of the app, by the decision of Mateus of 2026-12-27: the four of the redirect, the addresses that match no route, and those of NGINX, which also serves their font.
  - Depends on: 72
  - Owns: `server/internal/redirect/` for its pages, the line of `server/cmd/server/` that puts them in place, with its test, `deploy/nginx/nginx.conf`, `deploy/Dockerfile`, `deploy/smoke/smoke.sh`, and in the documents, "Pages outside the app" in `docs/design.md` and the role of NGINX in `docs/architecture.md`
  - Criteria: AC-RED-04, AC-RED-05, AC-RED-06 and AC-OPS-06 (the look of their pages, with the same status codes)
  - Verify: each page in the running environment, at 360 px and in desktop, with both instances stopped too, and the answers of the API are the same as before.
