-- The totals since creation, which outlive the events. A link with no visits
-- has no row.
-- name: GetTotals :one
SELECT total, last_visit_at FROM link_totals WHERE link_id = sqlc.arg(link_id)::uuid;

-- The visits of a link from since, included, to before, excluded, by the hour
-- or the day in UTC, whatever the time zone of the session. Only the periods
-- with visits have a row. The bounds on occurred_at keep the read to the
-- partitions of those days, and to the index of link and time.
-- name: CountVisits :many
SELECT date_trunc(sqlc.arg(unit)::text, occurred_at, 'UTC')::timestamptz AS start, count(*) AS visits
FROM access_events
WHERE link_id = sqlc.arg(link_id)::uuid
    AND occurred_at >= sqlc.arg(since)::timestamptz
    AND occurred_at < sqlc.arg(before)::timestamptz
GROUP BY 1;
