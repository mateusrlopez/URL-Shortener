-- First and last name of the accounts.

-- +goose Up
-- The accounts that exist are "Unnamed Account" until their owner changes it.
ALTER TABLE users
    ADD COLUMN first_name text NOT NULL DEFAULT 'Unnamed'
        CONSTRAINT users_first_name_length CHECK (char_length(first_name) BETWEEN 1 AND 50),
    ADD COLUMN last_name text NOT NULL DEFAULT 'Account'
        CONSTRAINT users_last_name_length CHECK (char_length(last_name) BETWEEN 1 AND 50);

-- A new account always says its names.
ALTER TABLE users
    ALTER COLUMN first_name DROP DEFAULT,
    ALTER COLUMN last_name DROP DEFAULT;

-- +goose Down
ALTER TABLE users
    DROP COLUMN first_name,
    DROP COLUMN last_name;
