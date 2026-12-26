-- name: UpsertUser :one
-- Creates the account, or returns the one that has the email, in one atomic
-- statement. The update changes nothing, the password and names included: it makes both
-- cases write a row and commit, so that they take the same time. It sets a
-- column outside every unique index: setting one inside would take the
-- strongest row lock, which also waits for inserts that refer to the account.
INSERT INTO users (email, password_hash, first_name, last_name)
VALUES (@email, @password_hash, @first_name, @last_name)
ON CONFLICT (email) DO UPDATE SET verified_at = users.verified_at
RETURNING id, verified_at, first_name;

-- name: GetUserByEmail :one
SELECT id, verified_at, first_name FROM users WHERE email = @email;

-- name: ReplaceEmailToken :execrows
-- Creates the token of a new link and cancels the earlier ones of the account
-- with the same purpose, in one atomic statement. Used tokens stay. A
-- verification token is not created for an account that is already verified:
-- no row is written. Other purposes have no such condition.
INSERT INTO email_tokens (hash, user_id, purpose, expires_at)
SELECT @hash, users.id, @purpose::text, @expires_at
FROM users
WHERE users.id = @user_id
    AND (@purpose::text <> 'verification' OR users.verified_at IS NULL)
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

-- name: GetUserForLogin :one
SELECT id, password_hash FROM users WHERE email = @email;

-- name: GetAccount :one
SELECT email, verified_at, first_name, last_name FROM users WHERE id = @id;

-- name: ChangeName :one
-- Changes nothing but the names: the sessions go on.
UPDATE users SET first_name = @first_name, last_name = @last_name
WHERE id = @id
RETURNING email, verified_at, first_name, last_name;

-- name: CreateSession :one
-- Creates the session and its first refresh token in one atomic statement,
-- only if the account still has the password hash that was checked. FOR SHARE
-- makes it wait for a change of password in progress and look again at what
-- that committed, and makes a change wait for this session to be committed, so
-- that it revokes it. The foreign key alone does neither. No row means that
-- the password changed.
WITH account AS (
    SELECT users.id AS account_id FROM users
    WHERE users.id = @user_id AND users.password_hash = @password_hash
    FOR SHARE
), session AS (
    INSERT INTO sessions (user_id, created_at, last_used_at)
    SELECT account_id, @now::timestamptz, @now::timestamptz FROM account
    RETURNING id
), token AS (
    INSERT INTO refresh_tokens (hash, session_id)
    SELECT @hash, id FROM session
)
SELECT id FROM session;

-- name: LockSessionOfToken :one
-- Locks the session of a refresh token until the transaction ends, so that
-- what is done to one session happens one at a time, on every instance. The
-- lock is the one of an update of no key: it does not block inserting tokens.
-- The session is returned as it is once the lock is held. The token is not
-- read here: this statement would not see what the previous holder wrote to it.
SELECT sessions.id, sessions.user_id, sessions.created_at, sessions.last_used_at, sessions.revoked_at
FROM sessions
WHERE sessions.id = (SELECT session_id FROM refresh_tokens WHERE hash = @hash)
FOR NO KEY UPDATE;

-- name: GetRefreshTokenUse :one
SELECT used_at FROM refresh_tokens WHERE hash = @hash;

-- name: MarkRefreshTokenUsed :exec
-- Keeps the first time, which the tolerance counts from.
UPDATE refresh_tokens SET used_at = @now::timestamptz WHERE hash = @hash AND used_at IS NULL;

-- name: AddRefreshToken :exec
INSERT INTO refresh_tokens (hash, session_id) VALUES (@hash, @session_id);

-- name: TouchSession :exec
-- The last use never goes back, whatever the clock of another instance says.
UPDATE sessions SET last_used_at = greatest(last_used_at, @now::timestamptz) WHERE id = @id;

-- name: RevokeSession :exec
UPDATE sessions SET revoked_at = @now::timestamptz WHERE id = @id AND revoked_at IS NULL;

-- name: RevokeSessionOfToken :exec
UPDATE sessions SET revoked_at = @now::timestamptz
WHERE id = (SELECT session_id FROM refresh_tokens WHERE hash = @hash)
    AND revoked_at IS NULL;

-- name: ReplaceRecoveryToken :execrows
-- ReplaceEmailToken for a recovery link. It also holds the account FOR SHARE,
-- so that it takes turns with a change of password: a link created before the
-- change commits is seen and canceled by it.
WITH account AS (
    SELECT users.id AS account_id FROM users WHERE users.id = @user_id FOR SHARE
)
INSERT INTO email_tokens (hash, user_id, purpose, expires_at)
SELECT @hash, account_id, 'password_recovery', @expires_at FROM account
ON CONFLICT (user_id, purpose) WHERE used_at IS NULL
DO UPDATE SET hash = excluded.hash, expires_at = excluded.expires_at;

-- name: GetRecoveryTokenAccount :one
-- The account of a recovery token that works now. It decides nothing: the
-- token is consumed later, by ConsumeRecoveryToken.
SELECT user_id FROM email_tokens
WHERE hash = @hash
    AND purpose = 'password_recovery'
    AND used_at IS NULL
    AND expires_at > @now::timestamptz;

-- name: ConsumeRecoveryToken :execrows
-- Of concurrent requests, only one finds the token unused.
UPDATE email_tokens
SET used_at = @now::timestamptz
WHERE hash = @hash
    AND user_id = @user_id
    AND purpose = 'password_recovery'
    AND used_at IS NULL
    AND expires_at > @now::timestamptz;

-- name: CancelRecoveryTokens :exec
-- A canceled token is marked as used, and stays.
UPDATE email_tokens SET used_at = @now::timestamptz
WHERE user_id = @user_id AND purpose = 'password_recovery' AND used_at IS NULL;

-- name: GetPasswordHash :one
SELECT password_hash FROM users WHERE id = @id;

-- name: ResetPassword :exec
-- The password of a reset by recovery link. The link proves that its holder
-- reads the email of the account, so it is verified too. An account already
-- verified keeps the time of its first verification.
UPDATE users
SET password_hash = @password_hash, verified_at = coalesce(verified_at, @now::timestamptz)
WHERE id = @id;

-- name: ReplacePassword :execrows
-- Changes the password only if it is still the one that was checked. Of
-- concurrent changes, one finds it so.
UPDATE users SET password_hash = @password_hash
WHERE id = @id AND password_hash = @checked_hash;

-- name: RevokeSessionsOfAccount :exec
UPDATE sessions SET revoked_at = @now::timestamptz
WHERE user_id = @user_id AND revoked_at IS NULL;
