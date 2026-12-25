package links

import (
	"time"
	"unicode/utf8"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

const (
	minAliasLength = 3
	maxAliasLength = 32
)

// cooldown is how long the alias of an ended link stays unavailable: 90 periods
// of 24 hours, which no time zone or daylight saving changes (AC-ALI-04).
const cooldown = 90 * 24 * time.Hour

// availableAt is when another link may take the alias of a link that ends at
// end. From that instant on, not only after it.
func availableAt(end time.Time) time.Time { return end.Add(cooldown) }

// checkAlias returns what is wrong with an alias, or "" for a valid one
// (AC-ALI-02). The alias is checked as it was sent: lowering the case first
// would turn some letters outside ASCII into ASCII ones. Its length is in
// characters, as the contract counts it.
func checkAlias(alias string) problem.FieldErrorCode {
	switch length := utf8.RuneCountInString(alias); {
	case length < minAliasLength:
		return problem.FieldErrorCodeTooShort
	case length > maxAliasLength:
		return problem.FieldErrorCodeTooLong
	case !validAlias(alias):
		return problem.FieldErrorCodeInvalidFormat
	}
	return ""
}
