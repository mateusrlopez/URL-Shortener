# Requirements

Source of truth for **what** the system does. The **how** is in [architecture.md](architecture.md), and the reasons are in the [ADRs](adr/).

## Goal

Rebuild the URL shortener as a **local scale lab** for studying software architecture and AI agent orchestration. There are no real users and no public deployment.

When goals conflict, the priority is:

1. Redirects work
2. Redirects are fast
3. Metrics are complete

## Glossary

| Term | Meaning |
|---|---|
| **Link** | A record that maps one key or one alias to a destination |
| **Key** | Random 7-character identifier, at `s.localhost/{key}` |
| **Alias** | Name chosen by the owner, at `s.localhost/a/{alias}` |
| **Destination** | The original URL a link redirects to |
| **Owner** | The account that created the link |
| **Event** | Record of one visit that resulted in a redirect |
| **Drop** | Event of a real visit that never reached the database |
| **Cooldown** | The 90 days during which the alias of an ended link cannot be reused |

## Acceptance criteria

Each criterion has a stable ID, and tests cite the ID they verify. Removed IDs are never reused.

### Redirect (`RED`)

- **AC-RED-01**: `GET /{key}` for an active link returns `302` with the exact destination in `Location` and `Cache-Control: no-store`.
- **AC-RED-02**: `GET /a/{alias}` behaves like AC-RED-01 and is case-insensitive.
- **AC-RED-03**: Keys are case-sensitive.
- **AC-RED-04**: An unknown key or alias returns `404`.
- **AC-RED-05**: An expired link returns `410`, and the page says it expired.
- **AC-RED-06**: A deactivated link returns `410`, and the page says it was deactivated. If a link was deactivated and its expiration time has also passed, whichever happened first counts, here and in AC-LNK-11. If both happened at the same instant, the link counts as expired.
- **AC-RED-07**: Once deactivation is confirmed, the link stops redirecting within 5 s on every instance.
- **AC-RED-08**: A link never redirects after its expiration time, even when cached.
- **AC-RED-09**: A newly created link works immediately, even if its address was requested before it existed. Exception: a link that reuses an alias may return the previous link's `410` for up to 5 s, if that address was visited just before.
- **AC-RED-10**: `HEAD` responds like `GET`, without a body and without producing an event.

### Links (`LNK`)

- **AC-LNK-01**: Only an account with a verified email can create links. Unauthenticated requests get `401`, unverified accounts get `403`.
- **AC-LNK-02**: A link has either a key or an alias, never both. Without an alias, it gets a random 7-character base62 key that is never reused.
- **AC-LNK-03**: A key collision during creation is resolved by retrying, with no error shown to the user.
- **AC-LNK-04**: Only absolute `http` or `https` destinations with a host and at most 2,048 characters are accepted. One with control characters, or with spaces at the ends, is refused, never corrected.
- **AC-LNK-05**: Destinations on the shortener's own domains or their subdomains are rejected.
- **AC-LNK-06**: Destinations on blocklisted domains or their subdomains are rejected. Here and in AC-LNK-05, a domain written in another way that a browser reads as the same one counts as the same.
- **AC-LNK-07**: The blocklist comes from a configuration file and applies only at creation. Existing links are unaffected.
- **AC-LNK-08**: Expiration is optional, set only at creation, and must be in the future.
- **AC-LNK-09**: The owner can deactivate a link. This is permanent, and repeating it is not an error.
- **AC-LNK-10**: The destination cannot change after creation.
- **AC-LNK-11**: The owner can list their links with pagination and see each one's creation date and status: active, expired or deactivated. An expired link shows when it expired, and a deactivated one when it was deactivated.
- **AC-LNK-12**: To any other account, someone else's link returns `404` from the API, as if it did not exist.

### Aliases (`ALI`)

- **AC-ALI-01**: The owner can choose an alias at creation, which takes the place of the random key.
- **AC-ALI-02**: An alias has 3 to 32 characters (ASCII letters, digits and hyphens) and is stored in lowercase.
- **AC-ALI-03**: An alias in use or in cooldown is refused with `409`, even for its previous owner.
- **AC-ALI-04**: Any verified account can take the alias 90 days after deactivation or expiration, whichever comes first.
- **AC-ALI-05**: When several requests compete for the same alias, exactly one succeeds.
- **AC-ALI-06**: Whoever reuses an alias never sees the previous link's metrics.

### Accounts and sessions (`AUT`)

- **AC-AUT-01**: Users can sign up with a first name, a last name, an email and a password of 12 to 128 characters, with no composition rules for the password.
- **AC-AUT-02**: Sign-up sends a single-use verification link, valid for 24 h, which can be resent.
- **AC-AUT-03**: Sign-up, resend, login and recovery do not reveal, each response on its own, whether an email has an account.
- **AC-AUT-04**: Login issues a 15-minute access token and a refresh token, both in `HttpOnly` cookies.
- **AC-AUT-05**: A session lasts 7 days without use, up to 30 days after login.
- **AC-AUT-06**: Each refresh replaces the refresh token. The previous one is tolerated for 10 s.
- **AC-AUT-07**: Reusing a refresh token after those 10 s ends that session.
- **AC-AUT-08**: Logout revokes the current session and clears the cookies.
- **AC-AUT-09**: Password recovery uses a single-use link, valid for 30 min. Resetting the password with it also verifies the email of the account. Changing the password cancels a recovery link already sent and not used.
- **AC-AUT-10**: An authenticated user can change their password by providing the current one.
- **AC-AUT-11**: Changing or recovering the password revokes every session, including the current one. An access token already issued may remain valid for up to 15 min. The response clears the cookies.
- **AC-AUT-12**: State-changing requests from another origin are refused with `403`.
- **AC-AUT-13**: Passwords are stored with Argon2id, and email and refresh tokens only as hashes. None of them appear in logs.
- **AC-AUT-14**: A session created on one instance works on the others.
- **AC-AUT-15**: An authenticated user can read their own account: first name, last name, email and whether it is verified. Without a valid session, the response is `401`.
- **AC-AUT-16**: The first and the last name are both required, with 1 to 50 characters each. They accept only letters of any script, with their accents, spaces, hyphens and apostrophes, straight or curly, and need at least one letter. Spaces at the ends are removed, and the case is kept as typed.
- **AC-AUT-17**: An authenticated user can change their first and last name, without the password. Sessions go on.
- **AC-AUT-18**: The emails to an account greet it by the first name it has stored.

### Rate limiting (`LIM`)

- **AC-LIM-01**: Each authentication route, including the password change, accepts 5 requests per IP every 15 min. Refresh and logout are exempt.
- **AC-LIM-02**: Each account can make 20 link creation requests per hour.
- **AC-LIM-03**: Excess requests get `429` with `Retry-After`.
- **AC-LIM-04**: Limits are shared across instances.
- **AC-LIM-05**: Limit values can be configured without code changes.

### Events (`EVT`)

- **AC-EVT-01**: Every `GET` that results in `302` produces an event, including from bots. `404`, `410` and `503` responses do not.
- **AC-EVT-02**: An event stores the time and the raw referrer, user agent and IP, plus the referrer domain, browser, operating system and device. The referrer domain is the host in lowercase, without port or leading `www.`. A referrer that is not `http` or `https` has no domain.
- **AC-EVT-03**: The recorded IP is the one NGINX sees. A header sent by the client cannot change it.
- **AC-EVT-04**: In normal operation, an event shows up in the metrics within 2 s.
- **AC-EVT-05**: An event delivered more than once is counted once.
- **AC-EVT-06**: Every drop is counted, by location and reason.
- **AC-EVT-07**: With 100,000 events pending, new events are rejected and counted, and redirects are unaffected.
- **AC-EVT-08**: If an instance crashes, another one processes the events it had already published.
- **AC-EVT-09**: Events are kept for 30 days and removed at most 1 day later.
- **AC-EVT-10**: Each link's total and last visit survive event removal.

### Dashboard (`DSH`)

- **AC-DSH-01**: The owner sees total visits and the last visit since creation.
- **AC-DSH-02**: The owner sees visits over the last 30 days by hour or by day (UTC), with empty periods shown as zero. The series ends at the current hour or day: the hours of today that have not come are not in it. In every view, the last 30 days are 30 calendar days in UTC, today included.
- **AC-DSH-03**: The owner sees the top 10 referrer domains, browsers, operating systems and devices for the last 30 days. Visits without a value count as one entry of their own.
- **AC-DSH-04**: The owner sees individual events, newest first, with cursor pagination. Each shows its time, masked IP, referrer domain, browser, operating system and device. New visits cause no repeated or skipped rows.
- **AC-DSH-05**: The API only returns masked IPs: last octet hidden for IPv4, only the first 48 bits for IPv6. An `x` takes the place of what is hidden, as in `203.0.113.x` and `2001:db8:4f::x`.
- **AC-DSH-06**: Dashboard queries have a time limit. When they exceed it they fail with `503`, without affecting redirects.

### Web interface (`WEB`)

- **AC-WEB-01**: The interface covers every account flow: sign-up, verification, login, logout, recovery, password change and name change.
- **AC-WEB-02**: The interface lets users create, copy, list and deactivate links.
- **AC-WEB-03**: On deactivation, the interface warns that it is permanent and may take up to 5 s.
- **AC-WEB-04**: The interface shows every dashboard view.
- **AC-WEB-05**: Reloading any application page works.
- **AC-WEB-06**: Every action shows a loading state and understandable errors.
- **AC-WEB-07**: The header shows the name of the account in place of the email. A long name has its last name shortened to the initial.

### Failures and operation (`OPS`)

- **AC-OPS-01**: With `redis-cache` down, redirects continue through PostgreSQL, and excess concurrent reads get `503`.
- **AC-OPS-02**: When `redis-cache` returns, caching resumes without a restart.
- **AC-OPS-03**: With PostgreSQL down, cached links work for up to 5 s, then return `503`.
- **AC-OPS-04**: With `redis-state` down, redirects continue, and events are dropped and counted.
- **AC-OPS-05**: With `redis-state` down, each instance enforces the AC-LIM-01 and AC-LIM-02 limits locally.
- **AC-OPS-06**: With two instances, losing one does not interrupt the service.
- **AC-OPS-07**: On graceful shutdown, an instance finishes in-flight requests and publishes its buffered events.
- **AC-OPS-08**: Each instance exposes `/metrics` with latency, drops, cache hits, circuit breaker state and pending events. NGINX does not expose it.
- **AC-OPS-09**: Migrations and periodic tasks never run concurrently across instances.
- **AC-OPS-10**: One command starts the full environment from a clean clone.

### Load (`LOD`)

Measured at the load generator, through NGINX, with a constant arrival rate, two instances, 100,000 links, 30 s of warm-up and 5 min of measurement. Reference machine: Intel i7-1165G7 (4 cores, 8 threads), 15 GB of RAM.

- **AC-LOD-01**: In the realistic scenario (Zipf 1.0), the system sustains 5,000 redirects/s with p99 < 20 ms. Sustained means at least 4,995 correct redirects per second: the rate, less the 0.1% that AC-LOD-02 tolerates.
- **AC-LOD-02**: In the realistic scenario, fewer than 0.1% of requests fail. Requests the generator could not start count as failures.
- **AC-LOD-03**: In the realistic scenario, at most 1% of events are dropped, comparing `302` responses received with events stored.
- **AC-LOD-04**: The single-link and no-repetition scenarios produce a report but never fail the run.
- **AC-LOD-05**: The report includes throughput, p50, p95, p99, errors, cache hit rate, drops by location, commit and machine.

## Out of scope

Nothing on this list may be implemented, not even partially. Adding an item requires changing this document first, with Mateus's approval.

- **Administration:** admin panel, moderation, teams and roles
- **Product extras:** QR codes, geolocation, export, preview page, bulk creation
- **Third-party API:** API keys, webhooks and a stable public contract
- **Infrastructure:** Kubernetes, Terraform, cloud, multiple regions, continuous deployment, public hosting
- **Links:** editing the destination, reactivation, creation without an account
- **Accounts:** external login, account deletion
- **Metrics:** unique visitors, bot detection
- **Protection:** rate limiting on redirects
- **Observability:** Prometheus, Grafana and distributed tracing

## Accepted limitations

- Metrics are approximate: a crash loses the events still in the buffer.
- Full IPs are stored for up to 31 days, and accounts cannot be deleted. A real deployment would require an LGPD (Brazilian data protection law) review.
- After the cooldown, old material may lead to someone else's destination.
- Mass requests for unknown keys reach the database, contained only by the concurrent read limit.
- Signing up and then logging in with the same password reveals whether the email already had an account, because unverified accounts can log in. The rate limit only slows this down.
- A new email link cancels the earlier ones just before it is sent. If sending fails, no link works until another one is requested. If two are requested almost at once, the last email to arrive may carry the canceled one.
- Someone can sign up with another person's email and a password of their own. If the owner later verifies that account, that person can log in to it until the owner recovers the password.
- Whoever signs up with another person's email also chooses the name that the emails to that address greet. The accepted characters leave no way to write a web address, but not every misleading text is refused.
- A name with a zero width joiner or non-joiner, which Persian and some Indic names use, is refused and has to be typed without it.
- A few invisible characters that Unicode counts as letters, such as the Hangul filler, are accepted, so a name can look empty.
- Ended sessions and their refresh tokens, kept only as hashes, are never removed from the database.
- Expired events are removed by the clock of each instance. One that is more than about 31 days ahead also removes current events.
- The removal of expired events gives way to reads and vacuums of the same table, so it may take longer than 1 day while they last.
