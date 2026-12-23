package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// clientGrace is how much longer than the server the client waits, so that the
// cancellation by PostgreSQL, which keeps the connection, arrives first.
const clientGrace = 250 * time.Millisecond

// limiter puts a deadline on each step on the database. pgx runs a step with
// the context that the Start method of its tracer returns, and hands that
// context to the End method.
type limiter struct{ timeout time.Duration }

var (
	_ pgx.QueryTracer       = limiter{}
	_ pgx.BatchTracer       = limiter{}
	_ pgx.CopyFromTracer    = limiter{}
	_ pgx.PrepareTracer     = limiter{}
	_ pgxpool.AcquireTracer = limiter{}
)

type cancelKey struct{}

func deadline(ctx context.Context, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(ctx, d)
	return context.WithValue(ctx, cancelKey{}, cancel)
}

func release(ctx context.Context) {
	if cancel, ok := ctx.Value(cancelKey{}).(context.CancelFunc); ok {
		cancel()
	}
}

func (l limiter) statement(ctx context.Context) context.Context {
	return deadline(ctx, l.timeout+clientGrace)
}

// TraceAcquireStart bounds the wait for a free connection.
func (l limiter) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	return deadline(ctx, l.timeout)
}

func (l limiter) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireEndData) {
	release(ctx)
}

func (l limiter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return l.statement(ctx)
}

func (l limiter) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	release(ctx)
}

func (l limiter) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	return l.statement(ctx)
}

func (l limiter) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}

func (l limiter) TraceBatchEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchEndData) {
	release(ctx)
}

func (l limiter) TraceCopyFromStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceCopyFromStartData) context.Context {
	return l.statement(ctx)
}

func (l limiter) TraceCopyFromEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceCopyFromEndData) {
	release(ctx)
}

func (l limiter) TracePrepareStart(ctx context.Context, _ *pgx.Conn, _ pgx.TracePrepareStartData) context.Context {
	return l.statement(ctx)
}

func (l limiter) TracePrepareEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TracePrepareEndData) {
	release(ctx)
}
