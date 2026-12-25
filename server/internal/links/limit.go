package links

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

// Limiter accepts a number of requests of each subject in a scope. Refused, it
// says how long until the next one is accepted.
type Limiter interface {
	Allow(ctx context.Context, scope, subject string) (wait time.Duration, allowed bool)
}

// creationScope is what the creation requests are counted in, apart from every
// authentication route.
const creationScope = "link-creation"

// limited counts the request against the limit of its account, whatever the
// address it comes from (AC-LIM-02), and runs next if it is accepted. Accepted,
// it counts whatever next answers. Over the limit, it has answered with 429 and
// Retry-After (AC-LIM-03), before anything of the body and before any query of
// the creation. It must be inside RequireAccount: a request without a session
// never gets here, nor one from another origin, so neither counts.
func (m *Module) limited(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account, ok := m.accounts.AccountID(r.Context())
		if !ok {
			m.fail(w, r, "read the account", errors.New("no account in the request"))
			return
		}
		wait, allowed := m.limiter.Allow(r.Context(), creationScope, formatID(ID(account.Bytes)))
		if !allowed {
			// Whole seconds, rounded up, so that waiting that long is enough.
			w.Header().Set("Retry-After", strconv.FormatInt(int64((wait+time.Second-1)/time.Second), 10))
			writeProblem(w, http.StatusTooManyRequests, problem.ProblemCodeRateLimited, nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}
