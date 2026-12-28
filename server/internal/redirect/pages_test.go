package redirect_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every page, the one that only NGINX uses included, is the same but for its
// texts, and has no color that is not in the theme of the web app.
func TestPagesShareTheLookOfTheApp(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("pages/*.html")
	if err != nil || len(files) != 5 {
		t.Fatalf("pages = %v, %v, want 5", files, err)
	}
	styles, err := filepath.Glob("../../../web/src/*/*.css")
	if err != nil || len(styles) == 0 {
		t.Fatalf("no stylesheet of the web app: %v", err)
	}
	var theme strings.Builder
	for _, name := range styles {
		theme.WriteString(read(t, name))
	}

	texts := regexp.MustCompile(`(<title>|<h1>|<p>)[^<]+`)
	color := regexp.MustCompile(`#[0-9a-f]{6}\b`)
	first := texts.ReplaceAllString(read(t, files[0]), "$1")
	for _, name := range files {
		if texts.ReplaceAllString(read(t, name), "$1") != first {
			t.Errorf("%s differs from %s in more than its texts", name, files[0])
		}
	}
	colors := color.FindAllString(first, -1)
	if len(colors) == 0 {
		t.Error("the pages have no color")
	}
	for _, value := range colors {
		if !strings.Contains(theme.String(), ": "+value+";") {
			t.Errorf("%s is not in the theme of the web app", value)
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
