package redirect

import (
	"io"
	"net/http"
	"strconv"
)

// page is a complete answer, fixed in advance: nothing from the request or from
// the link goes into it.
type page struct {
	status int
	body   string
}

var (
	notFoundPage = newPage(http.StatusNotFound,
		"Link not found", "There is no link at this address.")
	expiredPage = newPage(http.StatusGone,
		"Link expired", "This link has expired and no longer redirects.")
	deactivatedPage = newPage(http.StatusGone,
		"Link deactivated", "This link was deactivated and no longer redirects.")
	unavailablePage = newPage(http.StatusServiceUnavailable,
		"Temporarily unavailable", "The link could not be opened. Try again in a moment.")
)

// newPage builds a page that loads nothing: the style is inline, and the empty
// icon keeps browsers from asking for one.
func newPage(status int, title, text string) page {
	return page{status: status, body: `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="icon" href="data:,">
<title>` + title + `</title>
<style>
body { font-family: system-ui, sans-serif; margin: 4rem auto; max-width: 30rem; padding: 0 1rem; text-align: center; }
</style>
</head>
<body>
<h1>` + title + `</h1>
<p>` + text + `</p>
</body>
</html>
`}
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
