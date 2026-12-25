package links

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

// maxDestinationLength is in characters, as the database counts (AC-LNK-04).
const maxDestinationLength = 2048

// destinationRules are the domains that no destination may be on.
type destinationRules struct {
	own, blocked domains
}

// check returns why a destination is refused, or "" when it is accepted. It
// never changes the value: what is accepted is stored as it came.
func (d destinationRules) check(value string) problem.FieldErrorCode {
	switch {
	case value == "":
		return problem.FieldErrorCodeRequired
	case utf8.RuneCountInString(value) > maxDestinationLength:
		return problem.FieldErrorCodeTooLong
	}
	host, ok := destinationHost(value)
	switch {
	case !ok:
		return problem.FieldErrorCodeInvalidFormat
	case d.own.covers(host):
		return problem.FieldErrorCodeOwnDomain
	case d.blocked.covers(host):
		return problem.FieldErrorCodeBlockedDomain
	}
	return ""
}

// destinationHost returns the host of an absolute http or https URL, in the
// form it is compared in. Only the scheme and the authority are parsed: what
// follows them does not change where a browser goes, and stays as it is.
func destinationHost(value string) (string, bool) {
	// Control characters and spaces at the ends cannot reach Location as they
	// are, see fitsHeader in the redirect. U+FFFD is what decoding the body
	// puts in place of what it cannot read, so it is not what was sent.
	if strings.ContainsFunc(value, func(c rune) bool { return unicode.IsControl(c) || c == utf8.RuneError }) ||
		value != strings.TrimSpace(value) {
		return "", false
	}

	scheme, rest, ok := strings.Cut(value, "://")
	if !ok || !strings.EqualFold(scheme, "http") && !strings.EqualFold(scheme, "https") {
		return "", false
	}
	authority := rest
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		authority = rest[:end]
	}
	// A browser reads a backslash as a slash, and so would end the host there.
	// None gets through: url.Parse refuses it in the user and in the host, and
	// comparableHost refuses one that a conversion produces.
	u, err := url.Parse(scheme + "://" + authority)
	if err != nil {
		return "", false
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return "", false
		}
	}

	var host string
	if strings.HasPrefix(u.Host, "[") {
		host, err = comparableIPv6(u.Hostname())
	} else {
		host, err = comparableHost(u.Hostname())
	}
	return host, err == nil
}
