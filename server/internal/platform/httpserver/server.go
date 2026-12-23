// Package httpserver holds the HTTP server settings, the middleware and the
// health endpoints.
package httpserver

import (
	"log/slog"
	"net/http"
	"time"
)

// New returns a server with timeouts that stop slow clients from holding
// connections.
func New(handler http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		// Longer than the 60 s a proxy usually keeps an idle upstream
		// connection, so the proxy is the one to close it.
		IdleTimeout: 120 * time.Second,
		ErrorLog:    slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
}
