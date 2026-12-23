-- Accounts and the tokens sent by email, of the identity module.

-- +goose Up
CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    -- Normalized by the module: no surrounding spaces, all in lowercase.
    email text NOT NULL
        CONSTRAINT users_email_key UNIQUE
        CONSTRAINT users_email_normalized CHECK (email = lower(btrim(email)))
        CONSTRAINT users_email_length CHECK (char_length(email) BETWEEN 1 AND 254),
    -- Argon2id in its self-describing format, never a plain password.
    password_hash text NOT NULL
        CONSTRAINT users_password_hash_argon2id CHECK (starts_with(password_hash, '$argon2id$')),
    -- Null while the email is not verified.
    verified_at timestamptz
);

CREATE TABLE email_tokens (
    -- SHA-256 of the token. The token itself is only in the email.
    hash bytea PRIMARY KEY
        CONSTRAINT email_tokens_hash_length CHECK (octet_length(hash) = 32),
    user_id uuid NOT NULL
        CONSTRAINT email_tokens_user_id_fkey REFERENCES users (id),
    purpose text NOT NULL
        CONSTRAINT email_tokens_purpose CHECK (purpose IN ('verification', 'password_recovery')),
    expires_at timestamptz NOT NULL,
    -- Null while the token was not used.
    used_at timestamptz
);

-- One unused token for each account and purpose: a new one takes its place.
CREATE UNIQUE INDEX email_tokens_unused_key ON email_tokens (user_id, purpose)
    WHERE used_at IS NULL;

-- +goose Down
DROP TABLE email_tokens;
DROP TABLE users;
