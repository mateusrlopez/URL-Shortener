-- Tables of the links module. See docs/architecture.md and ADR 0008.

-- +goose Up
CREATE TABLE links (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    -- A user of the identity module: no foreign key across modules.
    owner_id       uuid        NOT NULL,
    -- The "C" collation compares bytes, so keys are case-sensitive whatever the
    -- collation of the database.
    key            text        COLLATE "C",
    -- Repeats across successive links: alias_claims says which one holds it.
    alias          text        COLLATE "C",
    destination    text        NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    expires_at     timestamptz,
    deactivated_at timestamptz,
    CONSTRAINT links_key_unique UNIQUE (key),
    CONSTRAINT links_key_or_alias CHECK (num_nonnulls(key, alias) = 1),
    CONSTRAINT links_key_format CHECK (key ~ '^[0-9A-Za-z]{7}$'),
    CONSTRAINT links_alias_format CHECK (alias ~ '^[0-9a-z-]{3,32}$'),
    CONSTRAINT links_destination_length CHECK (char_length(destination) <= 2048),
    -- Only the outline of an absolute http or https URL with a host. Full
    -- validation belongs to link creation.
    CONSTRAINT links_destination_http CHECK (destination ~* '^https?://[^/?#]')
);

CREATE TABLE alias_claims (
    -- In lowercase.
    alias        text        COLLATE "C" PRIMARY KEY,
    -- The link that holds the alias now. A link holds at most one.
    link_id      uuid        NOT NULL,
    -- When another link may take the alias. NULL means never.
    available_at timestamptz,
    CONSTRAINT alias_claims_link_unique UNIQUE (link_id),
    CONSTRAINT alias_claims_link_fkey FOREIGN KEY (link_id) REFERENCES links (id),
    CONSTRAINT alias_claims_alias_format CHECK (alias ~ '^[0-9a-z-]{3,32}$')
);

-- +goose Down
DROP TABLE alias_claims;
DROP TABLE links;
