package identity

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

// Limiter accepts a number of requests of each subject in a scope. Refused, it
// says how long until the next one is accepted.
type Limiter interface {
	Allow(ctx context.Context, scope, subject string) (wait time.Duration, allowed bool)
}

// The limited routes, each counted on its own (AC-LIM-01). Refresh, logout and
// the reading of the account are not limited.
const (
	signUpRoute   = "signup"
	verifyRoute   = "verify-email"
	resendRoute   = "resend-verification"
	loginRoute    = "login"
	recoveryRoute = "password-recovery"
	resetRoute    = "password-reset"
	changeRoute   = "password-change"
)

// limited counts the request against the limit of route for its IP. Over it, it
// has answered with 429 and Retry-After (AC-LIM-03). It reads nothing of the
// body, so a refused request costs no password computation. A request from
// another origin never gets here: RefuseOtherOrigins answers it first. Nor does
// a password change without a valid session, which RequireAccount answers.
func (m *Module) limited(w http.ResponseWriter, r *http.Request, route string) bool {
	wait, allowed := m.limiter.Allow(r.Context(), route, clientIP(r))
	if allowed {
		return false
	}
	// Whole seconds, rounded up, so that waiting that long is enough.
	w.Header().Set("Retry-After", strconv.FormatInt(int64((wait+time.Second-1)/time.Second), 10))
	writeProblem(w, http.StatusTooManyRequests, problem.ProblemCodeRateLimited, nil)
	return true
}

// clientIP is the address that the request is counted by, in one written form.
// It is the X-Real-IP that NGINX sets over whatever the client sent. A request
// without a single valid one did not come through NGINX: it is counted by the
// address of its connection, never left without a limit.
func clientIP(r *http.Request) string {
	if values := r.Header.Values("X-Real-IP"); len(values) == 1 {
		if ip, ok := parseIP(values[0]); ok {
			return ip
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		if ip, ok := parseIP(host); ok {
			return ip
		}
	}
	// One counter for all of these.
	return "unknown"
}

// parseIP writes an address one way: an IPv4 address mapped into IPv6 as IPv4,
// IPv6 compressed in lowercase, without a zone.
func parseIP(value string) (string, bool) {
	ip, err := netip.ParseAddr(value)
	if err != nil {
		return "", false
	}
	return ip.WithZone("").Unmap().String(), true
}
