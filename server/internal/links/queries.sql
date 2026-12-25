-- name: GetByKey :one
SELECT id, destination, expires_at, deactivated_at
FROM links
WHERE key = sqlc.arg(key)::text;

-- An alias resolves through its claim, never through links.alias, which repeats
-- across successive links.
-- name: GetByAlias :one
SELECT l.id, l.destination, l.expires_at, l.deactivated_at
FROM alias_claims AS c
JOIN links AS l ON l.id = c.link_id
WHERE c.alias = sqlc.arg(alias)::text;

-- The two arrays have the same length: unnest pairs them up.
-- name: InsertMissingKeyLinks :execrows
INSERT INTO links (owner_id, key, destination)
SELECT sqlc.arg(owner_id)::uuid, unnest(sqlc.arg(keys)::text[]), unnest(sqlc.arg(destinations)::text[])
ON CONFLICT (key) DO NOTHING;

-- name: InsertKeyLink :one
INSERT INTO links (owner_id, key, destination, expires_at)
VALUES (sqlc.arg(owner_id)::uuid, sqlc.arg(key)::text, sqlc.arg(destination)::text, sqlc.narg(expires_at))
RETURNING id, created_at, expires_at;
