package links_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/links/linkstest"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// AC-LNK-12, AC-ALI-06: only the owner has a link, also an expired or
// deactivated one, and every other case is ErrNotFound.
func TestOwnedLink(t *testing.T) {
	t.Parallel()
	db := testkit.Postgres(t)
	store := links.NewStore(db.Pool)
	mine := links.ID{0x01, 0x90, 0xb3, 0xc4, 0, 0, 0x70, 0, 0x80, 0, 0, 0, 0, 0, 0, 0x01}
	const account = "0190b3c4-0000-7000-8000-000000000001"

	past := time.Now().Add(-time.Hour)
	linkstest.Insert(t, db.Pool, linkstest.Link{Owner: account, Key: "Active7"})
	linkstest.Insert(t, db.Pool, linkstest.Link{Owner: account, Key: "Expired", ExpiresAt: &past})
	linkstest.Insert(t, db.Pool, linkstest.Link{Owner: account, Key: "Stopped", DeactivatedAt: &past})
	for _, key := range []string{"Active7", "Expired", "Stopped"} {
		var id string
		if err := db.Pool.QueryRow(t.Context(), "SELECT id::text FROM links WHERE key = $1", key).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{id, strings.ToUpper(id)} {
			if got, err := store.OwnedLink(t.Context(), mine, text); err != nil || got == (links.ID{}) {
				t.Errorf("%s: owner = %x, %v", key, got, err)
			}
		}
		for name, ask := range map[string]struct {
			owner links.ID
			id    string
		}{
			"another account": {links.ID{15: 2}, id},
			"unknown ID":      {mine, account},
			"no ID":           {mine, "not-a-uuid"},
		} {
			if got, err := store.OwnedLink(t.Context(), ask.owner, ask.id); !errors.Is(err, links.ErrNotFound) || got != (links.ID{}) {
				t.Errorf("%s: %s = %x, %v, want ErrNotFound", key, name, got, err)
			}
		}
	}
}
