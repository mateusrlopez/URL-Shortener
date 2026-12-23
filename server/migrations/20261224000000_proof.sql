-- +goose Up
CREATE TABLE proof_things (
    id bigint PRIMARY KEY,
    name text NOT NULL,
    note text,
    created_at timestamptz NOT NULL,
    ended_at timestamptz
);
-- A table of another module: no model may be generated for it.
CREATE TABLE proof_others (id bigint PRIMARY KEY);

-- +goose Down
DROP TABLE proof_others;
DROP TABLE proof_things;
