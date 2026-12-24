-- Sessions and their refresh tokens, of the identity module. Neither is ever
-- removed: an ended session is marked, and a used token stays.

-- +goose Up
CREATE TABLE sessions (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id uuid NOT NULL
        CONSTRAINT sessions_user_id_fkey REFERENCES users (id),
    -- The times come from the clock of the instance that writes them.
    created_at timestamptz NOT NULL,
    last_used_at timestamptz NOT NULL,
    -- Null while the session was not revoked. An expired session stays null.
    revoked_at timestamptz
);

-- To revoke every session of an account.
CREATE INDEX sessions_unrevoked_by_user ON sessions (user_id) WHERE revoked_at IS NULL;

CREATE TABLE refresh_tokens (
    -- SHA-256 of the token. The token itself is only in the cookie.
    hash bytea PRIMARY KEY
        CONSTRAINT refresh_tokens_hash_length CHECK (octet_length(hash) = 32),
    session_id uuid NOT NULL
        CONSTRAINT refresh_tokens_session_id_fkey REFERENCES sessions (id),
    -- When it was first presented. Null while it was not used.
    used_at timestamptz
);

-- +goose Down
DROP TABLE refresh_tokens;
DROP TABLE sessions;
