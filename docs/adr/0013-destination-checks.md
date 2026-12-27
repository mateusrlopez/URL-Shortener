# ADR 0013: Checks of a destination

**Status:** accepted on 2026-12-24 · **Decided by:** Mateus

## Context

A destination is stored once, never changes, and is sent byte for byte in `Location`. Two kinds of destination cause trouble:

- One with a control character, or with spaces at the ends, cannot be sent in a header. Its link would answer `503` forever.
- A browser converts a domain with letters outside ASCII before it opens it: `ｓ.localhost`, in wide letters, becomes `s.localhost`. Comparing the text as it came would let these domains through the blocklist and through the refusal of the shortener's own domains.

## Decision

- **Refuse, never correct:** the API refuses a destination with control characters or with spaces at the ends, with `invalid_format`. What it stores is always what it received.
- **The form helps:** the web app removes the spaces at the ends before it sends, because pasting often brings them.
- **Compare as the browser does:** the host is converted to its ASCII form with `golang.org/x/net/idna`, in lowercase and without a final dot, only to compare it. The destination is stored as it came.

## Alternatives

- **The API removes the spaces:** more tolerant, but the stored destination could differ from the one sent.
- **Refusing domains outside ASCII:** no new dependency, but people would have to know the `xn--` form of their own address.

## Consequences

- One more dependency, maintained by the Go team.
- Other clients of the API have to remove the spaces themselves.
- A look-alike domain, with a letter of another alphabet, is a different domain and passes, unless it is in the blocklist.

## When to revisit

If another way of writing a host reaches a blocked domain.

## Measured

Nothing was measured.

**When to revisit:** not observed: no other way of writing a host was recorded as reaching a blocked domain.
