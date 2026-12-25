-- The index of the list of an account's links (AC-LNK-11): a page reads its own
-- rows, newest first, by scanning it backwards from the cursor.
--
-- CONCURRENTLY leaves the table open to writes while the index is built, since
-- the instances of the previous version may still be serving. It cannot run in
-- a transaction, and a build that fails leaves an invalid index behind, which
-- the next run drops first.

-- +goose NO TRANSACTION

-- +goose Up
DROP INDEX CONCURRENTLY IF EXISTS links_owner_id_idx;
CREATE INDEX CONCURRENTLY links_owner_id_idx ON links (owner_id, id);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS links_owner_id_idx;
