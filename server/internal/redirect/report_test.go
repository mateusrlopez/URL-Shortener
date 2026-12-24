package redirect

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// The first failure is written, those of the next 10 s are counted, and the
// count goes with the next line.
func TestReportRate(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&out, nil))
	var r report
	for range 100 {
		r.log(t.Context(), logger, "failed", "error", "cause")
	}
	if n := strings.Count(out.String(), "\n"); n != 1 || !strings.Contains(out.String(), `"omitted":0`) {
		t.Fatalf("log:\n%s", out.String())
	}
	out.Reset()
	r.last = r.last.Add(-reportEvery - time.Millisecond)
	r.log(t.Context(), logger, "failed", "error", "cause")
	if !strings.Contains(out.String(), `"omitted":99`) {
		t.Errorf("log:\n%s", out.String())
	}
}
