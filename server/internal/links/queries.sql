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

-- The claim and its link, in one statement. The alias is claimed if it has no
-- row, or if the date of its row has passed: a NULL date never does. Without a
-- claim there is no link to insert, and no row is returned. The foreign key of
-- the claim is checked at the end of the statement, when the link exists.
-- name: InsertAliasLink :one
WITH claim AS (
    INSERT INTO alias_claims (alias, link_id, available_at)
    VALUES (sqlc.arg(alias)::text, uuidv7(), sqlc.narg(available_at))
    ON CONFLICT (alias) DO UPDATE
        SET link_id = excluded.link_id, available_at = excluded.available_at
        WHERE alias_claims.available_at <= sqlc.arg(now)::timestamptz
    RETURNING link_id, alias
)
INSERT INTO links (id, owner_id, alias, destination, expires_at)
SELECT link_id, sqlc.arg(owner_id)::uuid, alias, sqlc.arg(destination)::text, sqlc.narg(expires_at)
FROM claim
RETURNING id, created_at, expires_at;

-- One page of the links of an account, newest first: the IDs are UUID v7, which
-- grow with time. The first page starts before the largest UUID there is.
--
-- The row comparison and owner_id >= together mean that owner_id is the owner.
-- Written as owner_id =, the order would be by id alone, and PostgreSQL could
-- walk the primary key past the newer links of every other account. Written this
-- way, only the index on (owner_id, id) has the order, and a page reads its own
-- rows.
-- name: ListLinks :many
SELECT id, key, alias, destination, created_at, expires_at, deactivated_at
FROM links
WHERE (owner_id, id) < (sqlc.arg(owner_id)::uuid, sqlc.arg(before)::uuid)
    AND owner_id >= sqlc.arg(owner_id)::uuid
ORDER BY owner_id DESC, id DESC
LIMIT sqlc.arg(page_size)::int;

-- name: GetLink :one
SELECT id, key, alias, destination, created_at, expires_at, deactivated_at
FROM links
WHERE id = sqlc.arg(id)::uuid AND owner_id = sqlc.arg(owner_id)::uuid;

-- The link and its claim, in one statement, so that they change together. A
-- link already deactivated is left as it is, also by a request that waited for
-- the one that deactivated it. The claim is found by the ID of the link, never
-- by the alias, which another link may hold by now. LEAST ignores NULL, the date
-- of a link without expiration, and never makes a cooldown longer. The count is
-- 0 when the account has no such link.
-- name: DeactivateLink :one
WITH own AS (
    SELECT id FROM links
    WHERE id = sqlc.arg(id)::uuid AND owner_id = sqlc.arg(owner_id)::uuid
), ended AS (
    UPDATE links
    SET deactivated_at = sqlc.arg(now)::timestamptz
    FROM own
    WHERE links.id = own.id AND links.deactivated_at IS NULL
    RETURNING links.id
), released AS (
    UPDATE alias_claims
    SET available_at = LEAST(alias_claims.available_at, sqlc.arg(available_at)::timestamptz)
    FROM ended
    WHERE alias_claims.link_id = ended.id
)
SELECT count(*) FROM own;

-- Whether an account has a link, for the modules that serve data of one. The
-- owner is part of the condition: a link of another account is none.
-- name: OwnsLink :one
SELECT EXISTS (
    SELECT FROM links WHERE id = sqlc.arg(id)::uuid AND owner_id = sqlc.arg(owner_id)::uuid
);
