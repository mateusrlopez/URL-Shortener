package links

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"
)

// Blocklist is the domains that new links may not lead to (AC-LNK-06). The
// zero value blocks none.
type Blocklist struct{ domains domains }

// Len is how many domains are blocked, each counted once.
func (b Blocklist) Len() int { return len(b.domains) }

// LoadBlocklist reads the file of BLOCKLIST_FILE: one domain per line. Spaces
// at the ends of a line are ignored, and so are blank lines and lines that
// start with #. A file with no domain blocks none. Each domain is put in the
// form the hosts of destinations are compared in, and covers its subdomains. A
// line that is not a domain or an IP address makes the whole file invalid, and
// the error names it by number.
func LoadBlocklist(path string) (Blocklist, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		// The path is a setting, and not a secret.
		var failed *fs.PathError
		if errors.As(err, &failed) {
			err = failed.Err
		}
		return Blocklist{}, fmt.Errorf("read the blocklist file %q: %w", path, err)
	}

	list := domains{}
	// Some editors start a file with a byte order mark.
	lines := strings.Split(strings.TrimPrefix(string(content), "\ufeff"), "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		domain, ok := blocklistEntry(line)
		if !ok {
			return Blocklist{}, fmt.Errorf("blocklist file %q, line %d: not a domain or an IP address", path, i+1)
		}
		list[domain] = true
	}
	return Blocklist{domains: list}, nil
}

// blocklistEntry is stricter than the check of a destination: an entry that no
// host can match, such as a wildcard or a URL, is a mistake to report.
func blocklistEntry(line string) (string, bool) {
	if !utf8.ValidString(line) {
		return "", false
	}
	if address, ok := strings.CutPrefix(line, "["); ok {
		address, ok = strings.CutSuffix(address, "]")
		if !ok {
			return "", false
		}
		domain, err := comparableIPv6(address)
		return domain, err == nil
	}
	domain, err := comparableHost(line)
	if err != nil {
		return "", false
	}
	for label := range strings.SplitSeq(domain, ".") {
		if label == "" || strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
			return "", false
		}
	}
	return domain, true
}
