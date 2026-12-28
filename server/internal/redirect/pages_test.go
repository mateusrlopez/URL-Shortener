package redirect_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every page, the one that only NGINX uses included, is the same but for its
// texts, which are those of docs/design.md, and uses each color of the theme of
// the web app in its role.
func TestPagesFollowTheDesign(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("pages/*.html")
	if err != nil || len(files) != 5 {
		t.Fatalf("pages = %v, %v, want 5", files, err)
	}
	design := read(t, "../../../docs/design.md")
	texts := regexp.MustCompile(`<title>(.+)</title>|<h1>(.+)</h1>|<p>(.+)</p>`)
	first := texts.ReplaceAllString(read(t, files[0]), "")
	for _, name := range files {
		content := read(t, name)
		if texts.ReplaceAllString(content, "") != first {
			t.Errorf("%s differs from %s in more than its texts", name, files[0])
		}
		found := texts.FindAllStringSubmatch(content, -1)
		if len(found) != 3 {
			t.Fatalf("%s has %d texts, want the title, the heading and the sentence", name, len(found))
		}
		title, heading, sentence := found[0][1], found[1][2], found[2][3]
		if title != heading || !strings.Contains(design, "\n| "+title+" | "+sentence+" |") {
			t.Errorf("%s says %q, %q, %q, which is not in docs/design.md", name, title, heading, sentence)
		}
	}

	styles, err := filepath.Glob("../../../web/src/*/*.css")
	if err != nil || len(styles) == 0 {
		t.Fatalf("no stylesheet of the web app: %v", err)
	}
	var theme strings.Builder
	for _, name := range styles {
		theme.WriteString(read(t, name))
	}
	for role, use := range map[string]string{
		"background": " background: %s; ",
		"text":       " color: %s; ",
		"line":       " border-bottom: 1px solid %s; ",
		"danger":     " stroke: %s; ",
	} {
		value := regexp.MustCompile(`--color-` + role + `: (#[0-9a-f]{6});`).FindStringSubmatch(theme.String())
		if value == nil {
			t.Fatalf("the theme has no color %q", role)
		}
		if want := fmt.Sprintf(use, value[1]); !strings.Contains(first, want) {
			t.Errorf("the pages do not have %q, the color %q of the theme", want, role)
		}
	}
}

func read(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}
