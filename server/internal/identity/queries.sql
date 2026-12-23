-- name: UpsertUser :one
-- Creates the account, or returns the one that has the email, in one atomic
-- statement. The update changes nothing, the password included: it makes both
-- cases write a row and commit, so that they take the same time.
INSERT INTO users (email, password_hash)
VALUES (@email, @password_hash)
ON CONFLICT (email) DO UPDATE SET email = users.email
RETURNING id, verified_at;

-- name: GetUserByEmail :one
SELECT id, verified_at FROM users WHERE email = @email;

-- name: ReplaceEmailToken :exec
-- Creates the token of a new link and cancels the earlier ones of the account
-- with the same purpose, in one atomic statement. Used tokens stay.
INSERT INTO email_tokens (hash, user_id, purpose, expires_at)
VALUES (@hash, @user_id, @purpose, @expires_at)
ON CONFLICT (user_id, purpose) WHERE used_at IS NULL
DO UPDATE SET hash = excluded.hash, expires_at = excluded.expires_at;

-- name: VerifyEmail :one
-- Consumes the token and verifies its account in one atomic statement. Of
-- concurrent requests, only one finds the token unused.
WITH consumed AS (
    UPDATE email_tokens
    SET used_at = @now::timestamptz
    WHERE hash = @hash
        AND purpose = 'verification'
        AND used_at IS NULL
        AND expires_at > @now::timestamptz
    RETURNING user_id
)
UPDATE users
SET verified_at = coalesce(users.verified_at, @now::timestamptz)
FROM consumed
WHERE users.id = consumed.user_id
RETURNING users.id;
