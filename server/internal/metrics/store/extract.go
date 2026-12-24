package store

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	useragent "github.com/medama-io/go-useragent"
)

// clean replaces what PostgreSQL refuses in text, NUL and bytes that are not
// UTF-8, so that one header cannot fail the batch.
func clean(header string) string {
	const replacement = string(utf8.RuneError)
	return strings.ReplaceAll(strings.ToValidUTF8(header, replacement), "\x00", replacement)
}

// referrerDomain is the host of an http or https referrer, in lowercase,
// without port or one leading "www.". Anything else is empty (AC-EVT-02).
func referrerDomain(referrer string) string {
	u, err := url.Parse(referrer)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	// Percent-encoding can put into a host what a header cannot.
	host := u.Hostname()
	if !utf8.ValidString(host) || strings.ContainsFunc(host, func(r rune) bool {
		return r == utf8.RuneError || unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(host), "www.")
}

// agent is what a user agent tells. An empty field is an unknown value.
type agent struct{ browser, os, device string }

// userAgents is safe for concurrent use.
var userAgents = useragent.NewParser()

func parseAgent(header string) agent {
	parsed := userAgents.Parse(header)
	a := agent{browser: parsed.Browser().String(), os: parsed.OS().String()}
	// Bot detection is out of scope: what the library calls a bot has no device.
	if !parsed.IsBot() {
		a.device = parsed.Device().String()
	}
	return a
}
