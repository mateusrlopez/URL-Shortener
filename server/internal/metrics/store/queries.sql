-- name: ListPartitions :many
SELECT c.relname::text
FROM pg_catalog.pg_inherits AS i
JOIN pg_catalog.pg_class AS c ON c.oid = i.inhrelid
WHERE i.inhparent = 'access_events'::regclass;

-- The partitions with what tells whether the removal may take them. The range
-- is written in the time zone and date style of the session. A partition is not
-- attached while it is being detached, or if it is not a plain table.
-- name: DescribePartitions :many
SELECT
    n.nspname::text AS schema,
    c.relname::text AS name,
    (c.relkind = 'r' AND NOT i.inhdetachpending)::boolean AS attached,
    coalesce(pg_catalog.pg_get_expr(c.relpartbound, c.oid), '')::text AS bounds
FROM pg_catalog.pg_inherits AS i
JOIN pg_catalog.pg_class AS c ON c.oid = i.inhrelid
JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
WHERE i.inhparent = 'access_events'::regclass
ORDER BY c.relname;

-- One partition, as DescribePartitions gives it: no row when the table is not a
-- partition of access_events anymore.
-- name: DescribePartition :one
SELECT
    (c.relkind = 'r' AND NOT i.inhdetachpending)::boolean AS attached,
    coalesce(pg_catalog.pg_get_expr(c.relpartbound, c.oid), '')::text AS bounds
FROM pg_catalog.pg_inherits AS i
JOIN pg_catalog.pg_class AS c ON c.oid = i.inhrelid
JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
WHERE i.inhparent = 'access_events'::regclass
    AND n.nspname = sqlc.arg(schema)::text AND c.relname = sqlc.arg(name)::text;

-- Inserts the events that are not there yet and adds only those to the totals,
-- in one statement and therefore in one transaction. It returns how many it
-- inserted.
--
-- Concurrent batches share events and links, and each row locks until the
-- commit, so both inserts take their rows in one order: the events by primary
-- key, then the totals by link ID.
--
-- The arrays have the same length, and unnest pairs them up. An empty string in
-- an extracted value is stored as NULL.
-- name: InsertEvents :one
WITH inserted AS (
    INSERT INTO access_events (
        occurred_at, id, link_id, referrer, user_agent, ip, referrer_domain, browser, os, device
    )
    SELECT occurred_at, id, link_id, referrer, user_agent, ip,
        NULLIF(referrer_domain, ''), NULLIF(browser, ''), NULLIF(os, ''), NULLIF(device, '')
    FROM (
        SELECT
            unnest(sqlc.arg(occurred_ats)::timestamptz[]) AS occurred_at,
            unnest(sqlc.arg(ids)::uuid[]) AS id,
            unnest(sqlc.arg(link_ids)::uuid[]) AS link_id,
            unnest(sqlc.arg(referrers)::text[]) AS referrer,
            unnest(sqlc.arg(user_agents)::text[]) AS user_agent,
            unnest(sqlc.arg(ips)::inet[]) AS ip,
            unnest(sqlc.arg(referrer_domains)::text[]) AS referrer_domain,
            unnest(sqlc.arg(browsers)::text[]) AS browser,
            unnest(sqlc.arg(operating_systems)::text[]) AS os,
            unnest(sqlc.arg(devices)::text[]) AS device
    ) AS batch
    ORDER BY occurred_at, id
    ON CONFLICT (occurred_at, id) DO NOTHING
    RETURNING link_id, occurred_at
), totals AS (
    INSERT INTO link_totals AS t (link_id, total, last_visit_at)
    SELECT link_id, count(*), max(occurred_at)::timestamptz
    FROM inserted
    GROUP BY link_id
    ORDER BY link_id
    ON CONFLICT (link_id) DO UPDATE SET
        total = t.total + excluded.total,
        last_visit_at = greatest(t.last_visit_at, excluded.last_visit_at)
)
SELECT count(*) FROM inserted;
