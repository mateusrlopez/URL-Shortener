package links

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links/internal/db"
)

// ID is the UUID of a link or of its owner.
type ID [16]byte

// Target is what an address leads to. It says nothing about whether the link
// still redirects: the caller decides that from the two times, when it answers.
type Target struct {
	LinkID      ID
	Destination string
	// ExpiresAt is nil when the link never expires.
	ExpiresAt *time.Time
	// DeactivatedAt is nil while the link is not deactivated.
	DeactivatedAt *time.Time
}

// ErrNotFound means that no link matches: by address, or by ID among those of an
// account.
var ErrNotFound = errors.New("link not found")

// errKeyTaken means that another link already has the key.
var errKeyTaken = errors.New("key already taken")

// errAliasUnavailable means that the alias is in use or in cooldown.
var errAliasUnavailable = errors.New("alias unavailable")

// keyConstraint is the unique constraint of links.key, see the migration.
const keyConstraint = "links_key_unique"

// Store reads and writes the links in PostgreSQL. Its errors never carry a key,
// an alias or a destination.
type Store struct{ queries *db.Queries }

// NewStore returns a Store that uses pool.
func NewStore(pool *pgxpool.Pool) *Store { return &Store{queries: db.New(pool)} }

// ResolveKey returns the link of a key, which is case-sensitive. A key that
// cannot exist is ErrNotFound without a read of the database.
func (s *Store) ResolveKey(ctx context.Context, key string) (Target, error) {
	if !validKey(key) {
		return Target{}, ErrNotFound
	}
	row, err := s.queries.GetByKey(ctx, key)
	if err != nil {
		return Target{}, readError("resolve a key", err)
	}
	return Target{
		LinkID:        ID(row.ID.Bytes),
		Destination:   row.Destination,
		ExpiresAt:     row.ExpiresAt,
		DeactivatedAt: row.DeactivatedAt,
	}, nil
}

// ResolveAlias returns the link that holds an alias, in any case. An alias that
// cannot exist is ErrNotFound without a read of the database.
func (s *Store) ResolveAlias(ctx context.Context, alias string) (Target, error) {
	// Checked before lowering the case, which would turn some letters outside
	// ASCII into ASCII ones.
	if !validAlias(alias) {
		return Target{}, ErrNotFound
	}
	row, err := s.queries.GetByAlias(ctx, strings.ToLower(alias))
	if err != nil {
		return Target{}, readError("resolve an alias", err)
	}
	return Target{
		LinkID:        ID(row.ID.Bytes),
		Destination:   row.Destination,
		ExpiresAt:     row.ExpiresAt,
		DeactivatedAt: row.DeactivatedAt,
	}, nil
}

// createdLink is what the database stored of a new link.
type createdLink struct {
	ID        ID
	CreatedAt time.Time
	// ExpiresAt is nil when the link never expires.
	ExpiresAt *time.Time
}

// createKeyLink stores a link with a key. Only a key that another link has is
// errKeyTaken.
func (s *Store) createKeyLink(ctx context.Context, owner ID, key, destination string, expiresAt *time.Time) (createdLink, error) {
	row, err := s.queries.InsertKeyLink(ctx, db.InsertKeyLinkParams{
		OwnerID:     pgtype.UUID{Bytes: owner, Valid: true},
		Key:         key,
		Destination: destination,
		ExpiresAt:   expiresAt,
	})
	var refused *pgconn.PgError
	// 23505 is unique_violation.
	if errors.As(err, &refused) && refused.Code == "23505" && refused.ConstraintName == keyConstraint {
		return createdLink{}, errKeyTaken
	}
	if err != nil {
		return createdLink{}, fmt.Errorf("insert a link: %w", err)
	}
	return createdLink{ID: ID(row.ID.Bytes), CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt}, nil
}

// createAliasLink stores a link with an alias, in lowercase, and its claim,
// both or neither. An alias that is in use or in cooldown at now is
// errAliasUnavailable (AC-ALI-03, AC-ALI-05).
func (s *Store) createAliasLink(ctx context.Context, owner ID, alias, destination string, expiresAt *time.Time, now time.Time) (createdLink, error) {
	params := db.InsertAliasLinkParams{
		OwnerID:     pgtype.UUID{Bytes: owner, Valid: true},
		Alias:       alias,
		Destination: destination,
		ExpiresAt:   expiresAt,
		// PostgreSQL keeps microseconds, and this instant must not be rounded
		// forward.
		Now: now.UTC().Truncate(time.Microsecond),
	}
	// Without an expiration, the alias is never available again.
	if expiresAt != nil {
		available := availableAt(*expiresAt)
		params.AvailableAt = &available
	}
	row, err := s.queries.InsertAliasLink(ctx, params)
	if errors.Is(err, pgx.ErrNoRows) {
		return createdLink{}, errAliasUnavailable
	}
	if err != nil {
		return createdLink{}, fmt.Errorf("insert a link with an alias: %w", err)
	}
	return createdLink{ID: ID(row.ID.Bytes), CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt}, nil
}

// record is a link as it is stored, without its owner.
type record struct {
	ID ID
	// A link has Key or Alias, never both.
	Key, Alias  *string
	Destination string
	CreatedAt   time.Time
	// ExpiresAt is nil when the link never expires.
	ExpiresAt *time.Time
	// DeactivatedAt is nil while the link is not deactivated.
	DeactivatedAt *time.Time
}

// listLinks returns up to size links of owner whose ID comes before before,
// newest first.
func (s *Store) listLinks(ctx context.Context, owner, before ID, size int32) ([]record, error) {
	rows, err := s.queries.ListLinks(ctx, db.ListLinksParams{
		OwnerID:  pgtype.UUID{Bytes: owner, Valid: true},
		Before:   pgtype.UUID{Bytes: before, Valid: true},
		PageSize: size,
	})
	if err != nil {
		return nil, fmt.Errorf("list links: %w", err)
	}
	records := make([]record, len(rows))
	for i, row := range rows {
		records[i] = record{
			ID: ID(row.ID.Bytes), Key: row.Key, Alias: row.Alias, Destination: row.Destination,
			CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt, DeactivatedAt: row.DeactivatedAt,
		}
	}
	return records, nil
}

// getLink returns a link of owner. That of another account is ErrNotFound, as
// one that does not exist.
func (s *Store) getLink(ctx context.Context, owner, id ID) (record, error) {
	row, err := s.queries.GetLink(ctx, db.GetLinkParams{
		ID:      pgtype.UUID{Bytes: id, Valid: true},
		OwnerID: pgtype.UUID{Bytes: owner, Valid: true},
	})
	if err != nil {
		return record{}, readError("read a link", err)
	}
	return record{
		ID: ID(row.ID.Bytes), Key: row.Key, Alias: row.Alias, Destination: row.Destination,
		CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt, DeactivatedAt: row.DeactivatedAt,
	}, nil
}

// deactivate deactivates a link of owner at now, and starts the cooldown of its
// alias, both or neither (AC-LNK-09, AC-ALI-04). A link already deactivated is
// left as it is. One that had expired records the deactivation, and keeps the
// cooldown of its expiration. A link that owner does not have is ErrNotFound.
func (s *Store) deactivate(ctx context.Context, owner, id ID, now time.Time) error {
	// PostgreSQL keeps microseconds, and this instant must not be rounded
	// forward, past an expiration that has not come.
	now = now.UTC().Truncate(time.Microsecond)
	found, err := s.queries.DeactivateLink(ctx, db.DeactivateLinkParams{
		ID:          pgtype.UUID{Bytes: id, Valid: true},
		OwnerID:     pgtype.UUID{Bytes: owner, Valid: true},
		Now:         now,
		AvailableAt: availableAt(now),
	})
	if err != nil {
		return fmt.Errorf("deactivate a link: %w", err)
	}
	if found == 0 {
		return ErrNotFound
	}
	return nil
}

// KeyLink is a link with a key that the caller chose.
type KeyLink struct {
	Key         string
	Destination string
}

// InsertMissingKeyLinks creates, in one statement, the links whose key no link
// has yet, and returns how many it created. A link that already has one of the
// keys is left as it is. It serves the seed command: links that users create
// get a random key.
func (s *Store) InsertMissingKeyLinks(ctx context.Context, owner ID, links []KeyLink) (int64, error) {
	params := db.InsertMissingKeyLinksParams{
		OwnerID:      pgtype.UUID{Bytes: owner, Valid: true},
		Keys:         make([]string, len(links)),
		Destinations: make([]string, len(links)),
	}
	for i, link := range links {
		params.Keys[i], params.Destinations[i] = link.Key, link.Destination
	}
	created, err := s.queries.InsertMissingKeyLinks(ctx, params)
	if err != nil {
		return 0, fmt.Errorf("insert links: %w", err)
	}
	return created, nil
}

func readError(doing string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("%s: %w", doing, err)
}

// A key has 7 base62 characters (AC-LNK-02).
func validKey(key string) bool {
	if len(key) != 7 {
		return false
	}
	for i := range len(key) {
		if !isBase62(key[i]) {
			return false
		}
	}
	return true
}

// An alias has 3 to 32 ASCII letters, digits and hyphens (AC-ALI-02).
func validAlias(alias string) bool {
	if len(alias) < minAliasLength || len(alias) > maxAliasLength {
		return false
	}
	for i := range len(alias) {
		if !isBase62(alias[i]) && alias[i] != '-' {
			return false
		}
	}
	return true
}

func isBase62(c byte) bool {
	return '0' <= c && c <= '9' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z'
}
