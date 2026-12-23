-- This migration changes nothing. It proves that the migration step runs
-- before any module has tables, and goose fails when it finds no migrations.

-- +goose Up
SELECT 1;

-- +goose Down
SELECT 1;
