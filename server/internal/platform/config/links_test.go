package config

import (
	"strings"
	"testing"
)

// AC-LNK-05, AC-LNK-07: the short address and the blocklist file are settings,
// validated at startup.
func TestLinksSettings(t *testing.T) {
	load := func(env map[string]string) (Links, []string) {
		var problems []string
		links := loadLinks(func(name string) (string, bool) {
			v, ok := env[name]
			return v, ok
		}, func(name, rule string) { problems = append(problems, name+" "+rule) })
		return links, problems
	}

	for value, want := range map[string]string{
		"":                           "http://s.localhost:8080",
		"http://s.localhost:8140":    "http://s.localhost:8140",
		"HTTPS://S.Example.Invalid/": "https://s.example.invalid",
		"http://s.localhost:80":      "http://s.localhost:80",
	} {
		env := map[string]string{"BLOCKLIST_FILE": "blocklist.txt"}
		if value != "" {
			env["SHORT_URL"] = value
		}
		links, problems := load(env)
		if len(problems) != 0 || links.ShortURL != want || links.BlocklistFile != "blocklist.txt" {
			t.Errorf("SHORT_URL %q: %+v, %v; want %q", value, links, problems, want)
		}
	}

	for _, value := range []string{
		" ", "s.localhost", "ftp://s.localhost", "http://", "http://s.localhost/a",
		"http://user@s.localhost", "http://s.localhost?x=1", "http://s.localhost#x",
		"http://s.localhost:0", "http://s.localhost:", "http://sé.localhost",
	} {
		_, problems := load(map[string]string{"SHORT_URL": value, "BLOCKLIST_FILE": "x"})
		if len(problems) != 1 || !strings.HasPrefix(problems[0], "SHORT_URL ") {
			t.Errorf("SHORT_URL %q: problems = %v, want one naming it", value, problems)
		}
	}

	for _, env := range []map[string]string{{}, {"BLOCKLIST_FILE": ""}} {
		_, problems := load(env)
		if len(problems) != 1 || !strings.HasPrefix(problems[0], "BLOCKLIST_FILE ") {
			t.Errorf("%v: problems = %v, want one naming BLOCKLIST_FILE", env, problems)
		}
	}
}
