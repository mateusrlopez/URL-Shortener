package httpserver

import (
	"crypto/rand"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/observability"
)

// Instrument gives each request an ID, recovers panics, and records the
// request in the log and the metrics. next should be an *http.ServeMux, whose
// matched pattern becomes the route. The path, the query, the headers and the
// client address are never logged.
func Instrument(next http.Handler, logger *slog.Logger, metrics *observability.Metrics) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		r = r.WithContext(observability.WithRequestID(r.Context(), rand.Text()))
		rec := &recorder{ResponseWriter: w}

		defer func() {
			panicked := recover()
			abort := false
			if panicked != nil {
				// http.ErrAbortHandler is how a handler drops the connection
				// on purpose, so it is not reported.
				if panicked != http.ErrAbortHandler {
					logger.ErrorContext(r.Context(), "panic in handler",
						"panic", fmt.Sprint(panicked), "stack", string(debug.Stack()))
				}
				if rec.status == 0 && panicked != http.ErrAbortHandler {
					http.Error(rec, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				} else {
					// Too late for a 500: drop the connection, so the client
					// does not take a partial response as complete.
					abort = true
					rec.status = http.StatusInternalServerError
				}
			}

			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			route := route(r.Pattern)
			elapsed := time.Since(start)
			metrics.ObserveRequest(route, method(r.Method), status, elapsed)
			logger.Log(r.Context(), level(route, status), "request",
				"method", method(r.Method), "route", route, "status", status,
				"duration_ms", float64(elapsed.Microseconds())/1000)

			if abort {
				panic(http.ErrAbortHandler)
			}
		}()

		next.ServeHTTP(rec, r)
	})
}

// route turns a pattern such as "GET /healthz" into "/healthz".
func route(pattern string) string {
	if pattern == "" {
		return "unmatched"
	}
	if _, path, ok := strings.Cut(pattern, " "); ok {
		return path
	}
	return pattern
}

// method keeps arbitrary client methods out of labels and logs.
func method(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return m
	default:
		return "other"
	}
}

func level(route string, status int) slog.Level {
	switch {
	// Probes run all the time and would bury everything else.
	case route == healthPath || route == readyPath:
		return slog.LevelDebug
	case status >= http.StatusInternalServerError:
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// recorder remembers the response status. It is 0 until a header is sent.
type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(code int) {
	// Informational responses come before the final status.
	if r.status == 0 && code >= http.StatusOK {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
