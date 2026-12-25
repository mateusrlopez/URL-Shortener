package links

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links/internal/db"
)

// OwnedLink is how another module asks whether an account has a link. linkID is
// the ID as a route of the API received it, read as the routes of the links
// read it, and is returned parsed.
//
// The link of another account, an ID that no link has and a text that is no ID
// are all ErrNotFound (AC-LNK-12). A link that expired or was deactivated is
// still of its owner.
func (s *Store) OwnedLink(ctx context.Context, owner ID, linkID string) (ID, error) {
	id, ok := parseID(linkID)
	if !ok {
		return ID{}, ErrNotFound
	}
	owns, err := s.queries.OwnsLink(ctx, db.OwnsLinkParams{
		ID:      pgtype.UUID{Bytes: id, Valid: true},
		OwnerID: pgtype.UUID{Bytes: owner, Valid: true},
	})
	if err != nil {
		return ID{}, fmt.Errorf("check the owner of a link: %w", err)
	}
	if !owns {
		return ID{}, ErrNotFound
	}
	return id, nil
}
