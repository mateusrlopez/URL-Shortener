package identity

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

const (
	loginPath   = "/api/v1/auth/login"
	refreshPath = "/api/v1/auth/refresh"
	logoutPath  = "/api/v1/auth/logout"
	accountPath = "/api/v1/account"
)

// do sends a request with the headers and cookies given. Like send, it is safe
// to call from any goroutine.
func (in *instance) do(t testing.TB, method, path, body string, header map[string]string, cookies ...*http.Cookie) response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, in.server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Errorf("new request: %v", err)
		return response{}
	}
	req.Host = "app.localhost:8130"
	for name, value := range header {
		req.Header.Set(name, value)
	}
	for _, c := range cookies {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}
	resp, err := in.server.Client().Do(req)
	if err != nil {
		t.Errorf("%s %s: %v", method, path, err)
		return response{}
	}
	defer func() { _ = resp.Body.Close() }()
	content, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Errorf("read the body: %v", err)
	}
	return response{resp.StatusCode, resp.Header, string(content)}
}

func (in *instance) logIn(t testing.TB, email, password string) response {
	t.Helper()
	return in.send(t, http.MethodPost, loginPath, jsonBody(t, map[string]any{"email": email, "password": password}))
}

// cookie is the cookie that the response sets under name, or an empty one.
func (r response) cookie(name string) *http.Cookie {
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == name {
			return c
		}
	}
	return &http.Cookie{Name: name}
}

// session is what a browser keeps after a login or a refresh.
type session struct{ access, refresh *http.Cookie }

func sessionOf(t testing.TB, got response) session {
	t.Helper()
	wantStatus(t, got, http.StatusNoContent)
	s := session{got.cookie(accessCookie), got.cookie(refreshCookie)}
	if s.access.Value == "" || s.refresh.Value == "" {
		t.Errorf("Set-Cookie = %q, want both tokens", got.header.Values("Set-Cookie"))
	}
	return s
}

func (in *instance) refresh(t testing.TB, token *http.Cookie) response {
	t.Helper()
	return in.do(t, http.MethodPost, refreshPath, "", nil, token)
}

func (in *instance) logOut(t testing.TB, token *http.Cookie) response {
	t.Helper()
	return in.do(t, http.MethodPost, logoutPath, "", nil, token)
}

func (in *instance) account(t testing.TB, token *http.Cookie) response {
	t.Helper()
	return in.do(t, http.MethodGet, accountPath, "", nil, token)
}

// signedUp creates an account and returns the token of its verification email.
func (in *instance) signedUp(t testing.TB, email string) string {
	t.Helper()
	wantStatus(t, in.signUp(t, email, password), http.StatusAccepted)
	return in.smtp.nextToken(t, email)
}
