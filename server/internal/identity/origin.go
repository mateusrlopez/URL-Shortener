package identity

import (
	"net/http"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

// RefuseOtherOrigins serves mux, refusing with 403 every request that changes
// state and comes from another origin (AC-AUT-12). Any method but GET, HEAD and
// OPTIONS is taken to change state, on every route, so a route added later is
// covered. A request with neither Origin nor Sec-Fetch-Site passes: no current
// browser sends one.
func RefuseOtherOrigins(mux *http.ServeMux) http.Handler {
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The request never reaches mux, which would set the pattern that the
		// log and the metrics name the route by.
		_, r.Pattern = mux.Handler(r)
		writeProblem(w, http.StatusForbidden, problem.ProblemCodeOriginNotAllowed, nil)
	}))
	return protection.Handler(mux)
}
