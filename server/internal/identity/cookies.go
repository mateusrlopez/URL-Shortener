package identity

import (
	"net/http"
	"time"
)

// The cookies of api/openapi.yaml. A browser sends the access token with every
// API request, and the refresh token with the authentication routes only.
const (
	accessCookie      = "access_token"
	accessCookiePath  = basePath
	refreshCookie     = "refresh_token"
	refreshCookiePath = basePath + "/auth"
)

// sessionCookie is a cookie with the attributes that both tokens have. It has
// no Domain, so it goes back to app.localhost only.
func sessionCookie(name, path, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     path,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	}
}

// maxAge is the whole seconds of d, which the browser counts from its own
// clock. Less than one second expires the cookie at once: rounding up would
// outlive the session, and zero would leave out the attribute.
func maxAge(d time.Duration) int {
	if d < time.Second {
		return -1
	}
	return int(d / time.Second)
}

func setSessionCookies(w http.ResponseWriter, access, refresh string, refreshFor time.Duration) {
	http.SetCookie(w, sessionCookie(accessCookie, accessCookiePath, access, maxAge(accessTTL)))
	http.SetCookie(w, sessionCookie(refreshCookie, refreshCookiePath, refresh, maxAge(refreshFor)))
}

// clearSessionCookies expires both, with the path and the attributes they were
// set with.
func clearSessionCookies(w http.ResponseWriter) {
	http.SetCookie(w, sessionCookie(accessCookie, accessCookiePath, "", -1))
	http.SetCookie(w, sessionCookie(refreshCookie, refreshCookiePath, "", -1))
}

// cookieValue is the value of the cookie of the request, or "".
func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}
