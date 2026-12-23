package httpserver

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/observability"
)

// instrumented runs one request through Instrument and returns the response,
// the log and the metrics.
func instrumented(t *testing.T, mux *http.ServeMux, req *http.Request) (*httptest.ResponseRecorder, string, string) {
	t.Helper()
	var log bytes.Buffer
	metrics := observability.NewMetrics()
	handler := Instrument(mux, observability.NewLogger(&log, slog.LevelDebug), metrics)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	scrape := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(scrape, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec, log.String(), scrape.Body.String()
}

func records(t *testing.T, log string) []map[string]any {
	t.Helper()
	var all []map[string]any
	for line := range strings.Lines(log) {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line is not JSON: %v: %s", err, line)
		}
		all = append(all, record)
	}
	return all
}

func TestPanicBecomes500(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /boom", func(http.ResponseWriter, *http.Request) { panic("boom") })

	rec, log, metrics := instrumented(t, mux, httptest.NewRequest(http.MethodGet, "/boom", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "boom") {
		t.Errorf("response leaks the panic: %q", rec.Body)
	}
	got := records(t, log)
	if len(got) != 2 {
		t.Fatalf("got %d log records, want 2: %s", len(got), log)
	}
	if got[0]["panic"] != "boom" || got[0]["stack"] == nil {
		t.Errorf("panic record = %v", got[0])
	}
	if got[0]["request_id"] == nil || got[0]["request_id"] != got[1]["request_id"] {
		t.Errorf("records do not share a request ID: %s", log)
	}
	if !strings.Contains(metrics, `http_requests_total{code="500",method="GET",route="/boom"} 1`) {
		t.Errorf("500 not counted:\n%s", metrics)
	}
}

func TestPanicAfterResponseStartedDropsConnection(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /boom", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "partial")
		panic("boom")
	})
	handler := Instrument(mux, slog.New(slog.DiscardHandler), observability.NewMetrics())

	defer func() {
		if got := recover(); got != http.ErrAbortHandler {
			t.Errorf("recovered %v, want http.ErrAbortHandler", got)
		}
	}()
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/boom", nil))
}

func TestLabelsAndLogsDoNotCarryClientInput(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/items/{id}", func(http.ResponseWriter, *http.Request) {})

	tests := map[string]struct{ method, target, series string }{
		"pattern, not path": {
			http.MethodGet, "/items/private-path?token=private-query",
			`http_requests_total{code="200",method="GET",route="/items/{id}"} 1`,
		},
		"unknown path": {
			http.MethodGet, "/private-path",
			`http_requests_total{code="404",method="GET",route="unmatched"} 1`,
		},
		"unknown method": {
			"PRIVATE", "/items/1",
			`http_requests_total{code="200",method="other",route="/items/{id}"} 1`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.target, nil)
			req.RemoteAddr = "203.0.113.7:1234"
			req.Header.Set("Cookie", "session=private-cookie")
			req.Header.Set("Authorization", "Bearer private-authorization")
			req.Header.Set("X-Forwarded-For", "198.51.100.9")

			_, log, metrics := instrumented(t, mux, req)

			if !strings.Contains(metrics, tt.series) {
				t.Errorf("missing series %s in:\n%s", tt.series, metrics)
			}
			for _, secret := range []string{"private", "PRIVATE", "203.0.113.7", "198.51.100.9"} {
				if strings.Contains(log, secret) || strings.Contains(metrics, secret) {
					t.Errorf("%q reached the log or the metrics: %s", secret, log)
				}
			}
		})
	}
}
