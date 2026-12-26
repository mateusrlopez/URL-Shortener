package testkit

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The testkit repeats what the environment runs, except the settings of
// PostgreSQL below. These tests fail when one side changes without the other.

// postgresSettings is the command of PostgreSQL in the environment. The testkit
// does not run it, and its databases keep the defaults: these settings answer a
// stall under load with millions of events stored, which no test stores. See
// docs/architecture.md, "PostgreSQL settings".
var postgresSettings = []string{
	"postgres",
	"-c", "shared_buffers=1GB",
	"-c", "autovacuum_vacuum_insert_threshold=200000",
	"-c", "autovacuum_vacuum_insert_scale_factor=0",
}

func readFile(t *testing.T, path ...string) string {
	t.Helper()
	root, err := serverDir()
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(append([]string{root}, path...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// composeService returns the image and the command of a service. It reads only
// the layout that deploy/compose.yaml uses, and fails on any other.
func composeService(t *testing.T, name string) (image string, command []string) {
	t.Helper()
	_, service, found := strings.Cut(readFile(t, "..", "deploy", "compose.yaml"), "\n  "+name+":\n")
	if !found {
		t.Fatalf("compose.yaml has no service %q", name)
	}
	inCommand := false
	for line := range strings.Lines(service) {
		line = strings.TrimRight(line, "\n")
		if line != "" && !strings.HasPrefix(line, "    ") {
			break // the next service
		}
		if value, ok := strings.CutPrefix(line, "    image: "); ok {
			image = value
		}
		if item, ok := strings.CutPrefix(line, "      - "); ok && inCommand {
			if unquoted, err := strconv.Unquote(item); err == nil {
				item = unquoted
			}
			command = append(command, item)
			continue
		}
		inCommand = line == "    command:"
	}
	return image, command
}

func TestImagesAndRedisSettingsMatchCompose(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		service, image string
		command        []string
	}{
		{"postgres", postgresImage, postgresSettings},
		{"redis-cache", redisImage, cacheRole.command},
		{"redis-state", redisImage, stateRole.command},
	} {
		image, command := composeService(t, test.service)
		if image != test.image {
			t.Errorf("%s: compose.yaml runs %q, the testkit %q", test.service, image, test.image)
		}
		if !slices.Equal(command, test.command) {
			t.Errorf("%s: compose.yaml runs %q, the test expects %q", test.service, command, test.command)
		}
	}
}

func TestGooseVersionMatchesMigrationImage(t *testing.T) {
	t.Parallel()
	version := func(content, pattern string) string {
		match := regexp.MustCompile(pattern).FindStringSubmatch(content)
		if match == nil {
			t.Fatalf("no match for %q", pattern)
		}
		return match[1]
	}
	image := version(readFile(t, "..", "deploy", "Dockerfile"), `github\.com/pressly/goose/v3/cmd/goose@(\S+)`)
	module := version(readFile(t, "go.mod"), `github\.com/pressly/goose/v3 (\S+)`)
	if image != module {
		t.Errorf("deploy/Dockerfile installs goose %s, go.mod requires %s", image, module)
	}
}
