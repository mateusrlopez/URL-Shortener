-- The four rankings of the visits of a link from since, included, to before,
-- excluded, each with at most its 10 entries of most visits. The entry of the
-- visits without a value has an empty name, which no value has.
--
-- One statement, so that the four describe the same visits while events arrive,
-- and reads them once. dimension is 0 for the referrer domains, 1 for the
-- browsers, 2 for the operating systems and 3 for the devices, and the rows of
-- each come in their order: most visits first, then the names by code point,
-- and the entry without a value after every name it ties with.
--
-- The bounds on occurred_at keep the read to the partitions of those days, and
-- to the index of link and time.
-- name: RankVisits :many
WITH visits AS (
    -- COLLATE "C" compares bytes, which in UTF-8 is by code point: it gives the
    -- order of the names, and makes the sorts of the grouping cheaper.
    SELECT
        NULLIF(referrer_domain, '') COLLATE "C" AS referrer_domain,
        NULLIF(browser, '') COLLATE "C" AS browser,
        NULLIF(os, '') COLLATE "C" AS os,
        NULLIF(device, '') COLLATE "C" AS device
    FROM access_events
    WHERE link_id = sqlc.arg(link_id)::uuid
        AND occurred_at >= sqlc.arg(since)::timestamptz
        AND occurred_at < sqlc.arg(before)::timestamptz
), counted AS (
    -- GROUPING has a bit set for each column that the row is not grouped by.
    SELECT
        CASE GROUPING(referrer_domain, browser, os, device)
            WHEN 7 THEN 0 WHEN 11 THEN 1 WHEN 13 THEN 2 ELSE 3
        END AS dimension,
        COALESCE(referrer_domain, browser, os, device) AS name,
        count(*) AS total
    FROM visits
    GROUP BY GROUPING SETS ((referrer_domain), (browser), (os), (device))
), placed AS (
    SELECT
        dimension, name, total,
        row_number() OVER (PARTITION BY dimension ORDER BY total DESC, name NULLS LAST) AS place
    FROM counted
)
SELECT dimension::int AS dimension, COALESCE(name, '')::text AS name, total::bigint AS visits
FROM placed
WHERE place <= 10
ORDER BY dimension, place;
