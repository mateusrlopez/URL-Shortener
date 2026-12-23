package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Every End hook releases the timer that its Start hook created, which would
// otherwise live until it expired.
func TestLimiterReleasesItsTimers(t *testing.T) {
	l := limiter{timeout: time.Hour}
	hooks := map[string]struct {
		start func(context.Context) context.Context
		end   func(context.Context)
	}{
		"acquire": {
			func(ctx context.Context) context.Context {
				return l.TraceAcquireStart(ctx, nil, pgxpool.TraceAcquireStartData{})
			},
			func(ctx context.Context) { l.TraceAcquireEnd(ctx, nil, pgxpool.TraceAcquireEndData{}) },
		},
		"query": {
			func(ctx context.Context) context.Context {
				return l.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{})
			},
			func(ctx context.Context) { l.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{}) },
		},
		"batch": {
			func(ctx context.Context) context.Context {
				return l.TraceBatchStart(ctx, nil, pgx.TraceBatchStartData{})
			},
			func(ctx context.Context) { l.TraceBatchEnd(ctx, nil, pgx.TraceBatchEndData{}) },
		},
		"copy": {
			func(ctx context.Context) context.Context {
				return l.TraceCopyFromStart(ctx, nil, pgx.TraceCopyFromStartData{})
			},
			func(ctx context.Context) { l.TraceCopyFromEnd(ctx, nil, pgx.TraceCopyFromEndData{}) },
		},
		"prepare": {
			func(ctx context.Context) context.Context {
				return l.TracePrepareStart(ctx, nil, pgx.TracePrepareStartData{})
			},
			func(ctx context.Context) { l.TracePrepareEnd(ctx, nil, pgx.TracePrepareEndData{}) },
		},
	}
	for name, hook := range hooks {
		t.Run(name, func(t *testing.T) {
			ctx := hook.start(t.Context())
			if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
				t.Fatalf("after Start: deadline %v, error %v", ok, ctx.Err())
			}
			hook.end(ctx)
			if !errors.Is(ctx.Err(), context.Canceled) {
				t.Errorf("after End: error = %v, want context.Canceled", ctx.Err())
			}
		})
	}
}
