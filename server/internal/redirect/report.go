package redirect

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// reportEvery is the least time between two lines about one kind of failure.
const reportEvery = 10 * time.Second

// report writes why requests fail without a line for each of them: the request
// line already says that one failed. The first failure is written at once, and
// then at most one every reportEvery, with the number left out since the last.
type report struct {
	mu      sync.Mutex
	last    time.Time
	omitted int
}

func (r *report) log(ctx context.Context, logger *slog.Logger, message string, args ...any) {
	r.logAt(ctx, logger, slog.LevelError, message, args...)
}

// logAt is log at a level other than error.
func (r *report) logAt(ctx context.Context, logger *slog.Logger, level slog.Level, message string, args ...any) {
	r.mu.Lock()
	now := time.Now()
	if !r.last.IsZero() && now.Sub(r.last) < reportEvery {
		r.omitted++
		r.mu.Unlock()
		return
	}
	omitted := r.omitted
	r.last, r.omitted = now, 0
	r.mu.Unlock()
	logger.Log(ctx, level, message, append(args, "omitted", omitted)...)
}
