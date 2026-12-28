package redirect

import (
	_ "embed"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// The pages are files because the image of NGINX has them too, for the errors
// that it answers by itself (deploy/Dockerfile). Only NGINX uses
// page-not-found.html. They follow "Pages outside the app" of docs/design.md,
// and load nothing but the font, which NGINX serves.
var (
	//go:embed pages/not-found.html
	notFoundHTML string
	//go:embed pages/expired.html
	expiredHTML string
	//go:embed pages/deactivated.html
	deactivatedHTML string
	//go:embed pages/unavailable.html
	unavailableHTML string
)

// page is a complete answer, fixed in advance: nothing from the request or from
// the link goes into it.
type page struct {
	status int
	body   string
}

var (
	notFoundPage    = page{http.StatusNotFound, notFoundHTML}
	expiredPage     = page{http.StatusGone, expiredHTML}
	deactivatedPage = page{http.StatusGone, deactivatedHTML}
	unavailablePage = page{http.StatusServiceUnavailable, unavailableHTML}
)

// NotFoundPage serves next, which routes with mux, except for a GET or HEAD that
// matches no route: it gets the page of an unknown link instead of the plain
// text of mux. The API keeps the answers of mux, and so does a path that mux
// redirects to its clean form.
//
// It is not a route: a pattern for every path would also match a GET of an API
// path that only has other methods, and hide its 405.
func NotFoundPage(mux *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !strings.HasPrefix(r.URL.Path, "/api/") && isClean(r.URL.EscapedPath()) {
			if _, pattern := mux.Handler(r); pattern == "" {
				writePage(w, notFoundPage)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// isClean reports whether mux takes path as it is. It redirects one with an empty
// or a dot segment before looking for a route.
func isClean(name string) bool {
	clean := path.Clean(name)
	return name == clean || name == clean+"/"
}

func writePage(w http.ResponseWriter, p page) {
	header := w.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Content-Length", strconv.Itoa(len(p.body)))
	header.Set("Cache-Control", "no-store")
	w.WriteHeader(p.status)
	// net/http discards the body of a HEAD. A failed write means the client is
	// gone, and there is no one to tell.
	_, _ = io.WriteString(w, p.body)
}
