package links

import (
	"encoding/hex"
	"fmt"
	"time"
)

// apiLink is the link as the API answers it, at this moment. Every route that
// answers a link builds it here.
func (m *Module) apiLink(link record) Link {
	// One instant for the status and the dates, which never contradict it.
	current := status(link.ExpiresAt, link.DeactivatedAt, m.now())
	answer := Link{
		Id:          formatID(link.ID),
		Key:         link.Key,
		Alias:       link.Alias,
		Destination: link.Destination,
		Status:      current,
		CreatedAt:   link.CreatedAt.UTC(),
		ExpiresAt:   utc(link.ExpiresAt),
	}
	// A link that expired before it was deactivated is expired, and has no date
	// of deactivation (AC-RED-06, AC-LNK-11).
	if current == LinkStatusDeactivated {
		answer.DeactivatedAt = utc(link.DeactivatedAt)
	}
	switch {
	case link.Key != nil:
		answer.ShortUrl = m.shortURL + "/" + *link.Key
	case link.Alias != nil:
		answer.ShortUrl = m.shortURL + "/a/" + *link.Alias
	}
	return answer
}

// status is what a link is at now (AC-RED-06, AC-LNK-11). It is the rule that
// the redirect applies on its own, and a test holds the two together.
func status(expiresAt, deactivatedAt *time.Time, now time.Time) LinkStatus {
	// A link is expired from the instant of its expiration on.
	expired := expiresAt != nil && !now.Before(*expiresAt)
	// When both happened, the first one decides. At the same instant the link
	// had already expired.
	switch {
	case expired && (deactivatedAt == nil || !expiresAt.After(*deactivatedAt)):
		return LinkStatusExpired
	case deactivatedAt != nil:
		return LinkStatusDeactivated
	default:
		return LinkStatusActive
	}
}

// formatID writes an ID as a UUID.
func formatID(id ID) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:])
}

// parseID reads a UUID written as formatID writes it, in any case.
func parseID(text string) (ID, bool) {
	var id ID
	if len(text) != 36 || text[8] != '-' || text[13] != '-' || text[18] != '-' || text[23] != '-' {
		return id, false
	}
	digits := text[0:8] + text[9:13] + text[14:18] + text[19:23] + text[24:]
	if _, err := hex.Decode(id[:], []byte(digits)); err != nil {
		return ID{}, false
	}
	return id, true
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
