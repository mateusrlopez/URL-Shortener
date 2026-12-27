# ADR 0008: Random keys, aliases and cooldown

**Status:** accepted on 2026-12-23 · **Decided by:** Mateus

## Context

The previous version converted Snowflake IDs to base62 using `float64`. The lost precision produced identical keys for IDs from the same millisecond, and the database had no uniqueness constraint.

## Decision

- **One address per link:** either a key or an alias, never both. A database constraint enforces it.
- **Key:** 7 base62 characters from a cryptographic random source, unique in the database, retried on collision. Case-sensitive and never reused.
- **Alias:** optional, at `/a/{alias}`, case-insensitive, 3 to 32 ASCII letters, digits and hyphens.
- **Deactivation:** permanent.
- **Cooldown:** the alias becomes available to any account 90 days after deactivation or expiration.
- **Identity:** metrics belong to the link's internal ID, never to its key or alias.

## Alternatives

- **Encoded counter:** shorter keys without collisions, but easy to enumerate.
- **Scrambled counter:** no visible order, but dependent on a secret that can never change.
- **Key and alias on the same link:** a uniform model, but two addresses per link and two cache entries.
- **Aliases in the same space as keys:** shorter addresses, but with reserved words and conflicting case rules.
- **Never releasing aliases, or only to the same owner:** would prevent third parties from changing where they lead, but would exhaust names or require per-owner history.
- **Reactivation during the cooldown:** would fix mistakes, with one more state and an alias release to undo.

## Consequences

- There are about 3.5 trillion keys. Collisions will be extremely rare, so tests must force them.
- The `/a/` prefix removes the need for reserved words, but makes the address longer.
- The key is optional in the model, and lookups handle two cases.
- **After the cooldown, old material may lead to someone else's destination.**
- Not even the owner can reuse an alias before the 90 days, so a mistake at creation blocks the name for that long.

## When to revisit

If the cooldown proves inconvenient, the first option is an earlier release for the same owner.

## Measured

Nothing was measured.

**When to revisit:** not observed: there are no users.
