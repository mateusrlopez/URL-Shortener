-- One page of the visits of a link, newest first, those before the position
-- (before_at, before_id) only. The first page uses a position after every visit.
--
-- The index is of link and time: the bound on occurred_at starts the read at the
-- position and keeps it to the partitions up to it, and the comparison of the
-- pair leaves out the visits of that same instant already shown.
--
-- The link is compared with a list of one, and leads the order, on purpose. With
-- a plain equality the order would be that of the primary key too, of time and
-- ID, which the planner takes when few links share a day, and then a page reads
-- the visits of the other links. This way only the index of link and time gives
-- the order. It costs one more row of each day up to the position, as the days
-- are then merged instead of read one after the other.
--
-- The IP is masked here, so that the full one never leaves the database
-- (AC-DSH-05): what is left is the address of its /24 or, for IPv6, of its /48,
-- and an IPv4 written inside IPv6 is an IPv4. It is empty without an IP.
-- name: ListVisits :many
SELECT occurred_at, id,
    COALESCE(host(network(set_masklen(ip, CASE
        WHEN family(ip) = 4 THEN 24
        WHEN ip <<= inet '::ffff:0.0.0.0/96' THEN 120
        ELSE 48
    END))), '')::text AS masked_network,
    referrer_domain, browser, os, device
FROM access_events
WHERE link_id = ANY (ARRAY[sqlc.arg(link_id)::uuid])
    AND occurred_at <= sqlc.arg(before_at)::timestamptz
    AND (occurred_at, id) < (sqlc.arg(before_at)::timestamptz, sqlc.arg(before_id)::uuid)
ORDER BY link_id DESC, occurred_at DESC, id DESC
LIMIT sqlc.arg(max_rows)::int;
