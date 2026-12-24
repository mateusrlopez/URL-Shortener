-- Tables of the metrics module. See docs/architecture.md and ADR 0005.

-- +goose Up
-- One partition for each day in UTC, created by the server, see
-- server/internal/metrics/store. There is no default partition: with one,
-- attaching a partition would have to lock and scan it.
CREATE TABLE access_events (
    occurred_at     timestamptz NOT NULL,
    id              uuid        NOT NULL,
    -- A link of the links module: no foreign key across modules.
    link_id         uuid        NOT NULL,
    -- As received, empty when the request had none.
    referrer        text        NOT NULL,
    user_agent      text        NOT NULL,
    -- NULL only if the event came without a valid address.
    ip              inet,
    -- Extracted from the two headers. NULL means no value.
    referrer_domain text,
    browser         text,
    os              text,
    device          text,
    -- The partition key has to be part of it.
    PRIMARY KEY (occurred_at, id)
) PARTITION BY RANGE (occurred_at);

CREATE INDEX access_events_link_time ON access_events (link_id, occurred_at);

-- Kept after the events are removed.
CREATE TABLE link_totals (
    link_id       uuid        PRIMARY KEY,
    total         bigint      NOT NULL CONSTRAINT link_totals_total_positive CHECK (total > 0),
    last_visit_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE link_totals;
DROP TABLE access_events;
