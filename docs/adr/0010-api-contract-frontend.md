# ADR 0010: OpenAPI first and a React SPA

**Status:** accepted on 2026-12-23 · **Decided by:** Mateus

## Context

Agents will work on the server and the interface in parallel. In the previous version, the Vue interface used an `id` that the server never filled in.

## Decision

- `api/openapi.yaml` is written and approved before the implementation.
- Server types and interfaces come from **oapi-codegen**, on top of `net/http`. Client types come from **openapi-typescript**. The interface calls the API through **openapi-fetch**, typed by them.
- Interface rewritten in **React** with Vite and TypeScript, using React Router, TanStack Query, Tailwind and Recharts.
- Application on `app.localhost` and links on `s.localhost`.

## Alternatives

- **OpenAPI extracted from code:** the contract would be a consequence of the implementation, and the interface would have to wait for the server.
- **Manual types:** mismatches would only show up late.
- **Keeping Vue 3:** would reuse about 300 lines of screens, a small gain given the new scope.
- **HTML rendered by Go:** would remove the JSON API, but change the whole model.
- **`short.ly` through `/etc/hosts`:** it is a real third-party domain and would require setup on every machine.

## Consequences

- Server and interface move forward in parallel from the contract.
- The contract becomes a conflict point, so it only changes in its own slice.
- The TanStack Query cache is one more data layer to refresh after each change.
- Tools that do not resolve `*.localhost` must set the `Host` header.

## When to revisit

If maintaining the contract costs more than the mismatches it prevents.

## Measured

Nothing was measured about the cost of the contract or the mismatches it prevented. The build of the web app at slice 62 had a main chunk of 676.89 kB (201.53 gzip), 29.35 kB of CSS and a chart chunk of 394.84 kB (115.39 gzip), loaded only when there is a chart ([PR 68](https://github.com/mateusrlopez/URL-Shortener/pull/68)).

**When to revisit:** not assessed.
