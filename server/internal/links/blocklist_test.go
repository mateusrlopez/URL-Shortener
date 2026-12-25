package links_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
)

func writeBlocklist(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "blocklist.txt")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// AC-LNK-07: a missing or invalid file is an error, which names the line.
func TestLoadBlocklist(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]string{
		"empty":                "",
		"comments and blanks":  "# a comment\n\n   \n  # another\n",
		"domains":              "blocked.example\nBÜCHER.example.\n  spaced.example  \r\n",
		"byte order mark":      "\ufeff# comment\nblocked.example",
		"addresses":            "192.0.2.1\n[2001:db8::1]\n",
		"wide letters":         "ｂlocked.example\n",
		"an underscore is one": "a_b.invalid\n",
	} {
		if _, err := links.LoadBlocklist(writeBlocklist(t, content)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	for _, line := range []string{
		"https://blocked.example", "blocked.example/path", "blocked.example:80", "*.blocked.example",
		".blocked.example", "blocked..example", "blocked.example # why", "two.example other.example",
		"user@blocked.example", "xn--a.example", "bad\xff.example", ".", "[blocked.example]",
		"[192.0.2.1]", "2001:db8::1", "[2001:db8::1", "999.0.0.1", "a!b.example",
	} {
		_, err := links.LoadBlocklist(writeBlocklist(t, "# first\nfine.example\n"+line+"\n"))
		if err == nil || !strings.Contains(err.Error(), "line 3") {
			t.Errorf("%q: error = %v, want one naming line 3", line, err)
		}
	}

	missing := filepath.Join(t.TempDir(), "none.txt")
	if _, err := links.LoadBlocklist(missing); err == nil || !strings.Contains(err.Error(), "none.txt") {
		t.Errorf("missing file: error = %v, want one naming it", err)
	}
	// Docker makes a directory when the file to mount is missing.
	if _, err := links.LoadBlocklist(t.TempDir()); err == nil {
		t.Error("a directory was accepted")
	}
}

// The file of the repository loads, and holds only reserved domains.
func TestDefaultBlocklist(t *testing.T) {
	t.Parallel()
	const path = "../../../deploy/blocklist.txt"
	if _, err := links.LoadBlocklist(path); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(content)) {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") &&
			!strings.HasSuffix(line, ".example") && !strings.HasSuffix(line, ".invalid") {
			t.Errorf("%q is not a reserved domain", line)
		}
	}
}
