# ADR 0006: JWT and refresh token in cookies

**Status:** accepted on 2026-12-23 · **Decided by:** Mateus

## Context

The system has password accounts, several instances, and an SPA on the same domain as the API.

## Decision

- 15-minute access JWT, validated without a database read. It is signed and validated with **golang-jwt/jwt**.
- Rotating refresh token, stored as a hash in PostgreSQL: 7 days without use, 30 at most.
- 10 s reuse tolerance for concurrent tabs. After that, the session ends.
- Both in `HttpOnly` cookies, with `SameSite=Lax` and origin checks against CSRF.
- Changing or recovering the password revokes every session.
- Argon2id for passwords, with a 12-character minimum. It comes from `golang.org/x/crypto/argon2`.

## Alternatives

- **Session in PostgreSQL:** immediate revocation, with no rotation or refresh.
- **Session in Redis:** native expiration, but management would depend on it.
- **Access token in memory, refresh in a cookie:** lowers CSRF risk, but every reload needs a refresh.
- **`localStorage`:** an XSS would steal the refresh token.
- **CSRF token:** does not depend on origin headers, but adds code on both sides.
- **External or local provider (OIDC):** no passwords to store, with an external dependency or a heavy service.

## Consequences

- **With so little management traffic, the JWT has no clear advantage over a database session.** It was chosen to learn rotation and reuse detection.
- A revoked session may remain valid for up to 15 min.
- A stolen refresh token used within the 10 s is not detected at that moment.
- Changing the JWT secret invalidates every access token, but sessions recover by refreshing.

## When to revisit

If immediate revocation becomes necessary.

## Measured

One Argon2id computation took 21 to 24 ms and 19 MiB on the reference machine ([PR 23](https://github.com/mateusrlopez/URL-Shortener/pull/23)). Nothing was measured about sessions.

**When to revisit:** not reached: no requirement asks for immediate revocation.
