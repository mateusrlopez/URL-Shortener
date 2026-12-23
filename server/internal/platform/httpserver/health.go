package httpserver

import (
	"io"
	"net/http"
	"sync/atomic"
)

const (
	healthPath = "/healthz"
	readyPath  = "/readyz"
)

// Readiness says whether the instance should receive traffic. The zero value
// is not ready. It deliberately ignores databases: an instance can still
// answer from the cache while one is down.
type Readiness struct{ ready atomic.Bool }

// Set changes the readiness.
func (r *Readiness) Set(ready bool) { r.ready.Store(ready) }

// RegisterHealth adds /healthz and /readyz to mux.
func RegisterHealth(mux *http.ServeMux, readiness *Readiness) {
	mux.HandleFunc("GET "+healthPath, func(w http.ResponseWriter, _ *http.Request) {
		writeStatus(w, http.StatusOK, "ok\n")
	})
	mux.HandleFunc("GET "+readyPath, func(w http.ResponseWriter, _ *http.Request) {
		if !readiness.ready.Load() {
			writeStatus(w, http.StatusServiceUnavailable, "not ready\n")
			return
		}
		writeStatus(w, http.StatusOK, "ready\n")
	})
}

func writeStatus(w http.ResponseWriter, code int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	// A failed write means the client is gone, and there is no one to tell.
	_, _ = io.WriteString(w, body)
}
