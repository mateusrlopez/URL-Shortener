package config

import (
	"errors"
	"strings"
	"testing"
)

func TestLoadMailValues(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"DATABASE_URL": databaseURL,
		"APP_URL":      "HTTPS://App.Localhost:8130/",
		"SMTP_ADDR":    "mailpit:1025",
		"MAIL_FROM":    "shortener@example.com",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AppURL != "https://app.localhost:8130" {
		t.Errorf("AppURL = %q", cfg.AppURL)
	}
	if want := (Mail{SMTPAddr: "mailpit:1025", From: "shortener@example.com"}); cfg.Mail != want {
		t.Errorf("Mail = %+v, want %+v", cfg.Mail, want)
	}
}

func TestLoadRejectsMailSettings(t *testing.T) {
	const value = "s3cr3t-value"
	tests := map[string][]string{
		"APP_URL": {
			"", value, "app.localhost", "app.localhost:8080", "//app.localhost", "ftp://app.localhost",
			"http://", "http://:8080", "http://app.localhost/path", "http://app.localhost?x=" + value,
			"http://app.localhost#" + value, "http://app.localhost?", "http://user:" + value + "@app.localhost",
			"http://app.localhost:0", "http://app.localhost:65536", "http://app.localhost:",
			"http://[::1]:8080", "http://app.{x}", "http://app localhost",
		},
		"SMTP_ADDR": {"", value, "mailpit", ":1025", "mailpit:0", "mailpit:65536", "mailpit:smtp"},
		"MAIL_FROM": {
			"", value, "Name <a@example.com>", "<a@example.com>", "a@example.com\r\nBcc: b@example.com",
			"a@example.com, b@example.com", " a@example.com",
		},
	}
	for name, values := range tests {
		for _, v := range values {
			_, err := Load(env(map[string]string{"DATABASE_URL": databaseURL, name: v}))

			var invalid *Error
			if !errors.As(err, &invalid) {
				t.Errorf("%s=%q: error = %v, want *Error", name, v, err)
				continue
			}
			if len(invalid.Problems) != 1 || !strings.HasPrefix(invalid.Problems[0], name+" must be") {
				t.Errorf("%s=%q: problems = %q", name, v, invalid.Problems)
			}
			if strings.Contains(err.Error(), value) {
				t.Errorf("%s: error prints the value: %v", name, err)
			}
		}
	}
}
