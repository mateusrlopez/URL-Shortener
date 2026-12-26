package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// AC-LNK-01, AC-LNK-05, AC-LNK-06, AC-AUT-12: with the real identity module,
// only a verified account creates a link, and one verified after its login does
// not log in again. The link then redirects.
func TestLinkCreationIsWired(t *testing.T) {
	addr, messages := slowSMTPServer(t, 0)
	db := testkit.Postgres(t)
	blocklist := filepath.Join(t.TempDir(), "blocklist.txt")
	if err := os.WriteFile(blocklist, []byte("blocked.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := build(t, config.Config{
		AppURL:   "http://app.localhost:8080",
		Database: testDatabase(db.DSN),
		Mail:     config.Mail{SMTPAddr: addr, From: "no-reply@app.localhost"},
		Links:    config.Links{ShortURL: "http://s.localhost:8080", BlocklistFile: blocklist},
	})
	t.Cleanup(a.managementDB.Close)
	t.Cleanup(a.redirectDB.Close)
	t.Cleanup(func() { a.accounts.Close(context.Background()) })

	var cookies []*http.Cookie
	send := func(host, path, body, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body))
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		a.public.Handler.ServeHTTP(rec, req)
		return rec
	}
	const app, path = "app.localhost:8080", "/api/v1/links"
	create := func(destination string) *httptest.ResponseRecorder {
		return send(app, path, `{"destination":"`+destination+`"}`, "")
	}
	want := func(rec *httptest.ResponseRecorder, status int, part string) {
		t.Helper()
		if rec.Code != status || !strings.Contains(rec.Body.String(), part) {
			t.Fatalf("answer = %d %s, want %d with %q", rec.Code, rec.Body, status, part)
		}
	}

	want(create("https://example.com/"), http.StatusUnauthorized, `"unauthenticated"`)

	const account = `{"firstName":"Ana","lastName":"Lima","email":"person@example.com","password":"a long fictitious password"}`
	want(send(app, "/api/v1/auth/signup", account, ""), http.StatusAccepted, "")
	token := regexp.MustCompile(`#token=([A-Za-z0-9_-]+)`).FindStringSubmatch(receive(t, messages))
	if token == nil {
		t.Fatal("no verification link")
	}
	login := send(app, "/api/v1/auth/login", account, "")
	cookies = login.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("login = %d %s", login.Code, login.Body)
	}
	want(create("https://example.com/"), http.StatusForbidden, `"email_not_verified"`)

	want(send(app, "/api/v1/auth/verify-email", `{"token":"`+token[1]+`"}`, ""), http.StatusNoContent, "")
	rec := create("https://example.com/wired")
	want(rec, http.StatusCreated, `"shortUrl":"http://s.localhost:8080/`)
	var link struct{ Key string }
	if err := json.Unmarshal(rec.Body.Bytes(), &link); err != nil {
		t.Fatal(err)
	}

	visit := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/"+link.Key, nil)
	req.Host = "s.localhost:8080"
	a.public.Handler.ServeHTTP(visit, req)
	if visit.Code != http.StatusFound || visit.Header().Get("Location") != "https://example.com/wired" {
		t.Errorf("visit = %d %q", visit.Code, visit.Header().Get("Location"))
	}

	want(create("https://s.localhost/x"), http.StatusUnprocessableEntity, `"own_domain"`)
	want(create("https://www.blocked.example/"), http.StatusUnprocessableEntity, `"blocked_domain"`)
	for _, origin := range []string{"http://s.localhost:8080", "http://evil.example"} {
		want(send(app, path, `{"destination":"https://example.com/"}`, origin),
			http.StatusForbidden, `"origin_not_allowed"`)
	}
	for _, host := range []string{"s.localhost:8080", "127.0.0.1", "other.localhost"} {
		if rec := send(host, path, `{"destination":"https://example.com/"}`, ""); rec.Code != http.StatusNotFound {
			t.Errorf("POST %s%s = %d, want 404", host, path, rec.Code)
		}
	}
}

// AC-LNK-07: a missing or invalid blocklist file prevents startup, with a
// message that names the line. An empty one or a valid one does not, and the
// log says once how many domains were loaded, never which.
func TestStartupReadsTheBlocklist(t *testing.T) {
	dir := t.TempDir()
	file := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for name, test := range map[string]struct {
		path string
		code int
		log  string
	}{
		"not set":  {"", 1, "BLOCKLIST_FILE is required"},
		"missing":  {filepath.Join(dir, "none.txt"), 1, "read the blocklist file"},
		"invalid":  {file("invalid.txt", "fine.example\nhttps://blocked.example\n"), 1, "line 2"},
		"empty":    {file("empty.txt", ""), 0, `"msg":"blocklist loaded","domains":0}`},
		"comments": {file("comments.txt", "# x\n\n"), 0, `"msg":"blocklist loaded","domains":0}`},
		// The same domain written twice counts once.
		"valid": {file("valid.txt", "# x\nblocked.example\nBLOCKED.example.\nother.invalid\n"), 0,
			`"msg":"blocklist loaded","domains":2}`},
	} {
		env := map[string]string{
			"HTTP_ADDR": "127.0.0.1:0", "METRICS_ADDR": "127.0.0.1:0", "DATABASE_URL": downDatabase,
			"REDIS_CACHE_ADDR": downRedis, "REDIS_STATE_ADDR": downRedis, "JWT_SECRET": testJWTSecret,
			"BLOCKLIST_FILE": test.path,
		}
		// Done already: a server that starts shuts down at once.
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var out bytes.Buffer
		code := run(ctx, func(name string) (string, bool) {
			v, ok := env[name]
			return v, ok
		}, &out)
		if code != test.code || !strings.Contains(out.String(), test.log) {
			t.Errorf("%s: exit %d, want %d and %q in %s", name, code, test.code, test.log, &out)
		}
		loaded := 1 - test.code
		if n := strings.Count(out.String(), "blocklist loaded"); n != loaded {
			t.Errorf("%s: the number was logged %d times, want %d", name, n, loaded)
		}
		if text := strings.ToLower(out.String()); strings.Contains(text, "blocked.example") || strings.Contains(text, "other.invalid") {
			t.Errorf("%s: the log names a domain: %s", name, &out)
		}
	}
}
