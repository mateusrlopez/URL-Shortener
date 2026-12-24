package consume

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
)

// reportEvery is the least time between two lines with the same message.
const reportEvery = 10 * time.Second

// report writes what goes wrong without a line for each batch: the first time
// at once, and then at most one every reportEvery for each message, with the
// number left out since the last. more are further attributes of the line.
type report struct {
	mu   sync.Mutex
	seen map[string]*reported
}

type reported struct {
	last    time.Time
	omitted int
}

func (r *report) log(ctx context.Context, logger *slog.Logger, msg, cause string, more ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen == nil {
		r.seen = map[string]*reported{}
	}
	s := r.seen[msg]
	if s == nil {
		s = &reported{}
		r.seen[msg] = s
	}
	now := time.Now()
	if !s.last.IsZero() && now.Sub(s.last) < reportEvery {
		s.omitted++
		return
	}
	logger.WarnContext(ctx, msg, append([]any{"cause", cause, "omitted", s.omitted}, more...)...)
	s.last, s.omitted = now, 0
}

// cause says why a call failed, in words that are safe to log. The text of the
// error is never used: PostgreSQL and Redis may quote the values they were
// given, which hold referrers, user agents and addresses, and network errors
// name addresses.
func cause(err error) string {
	var database *pgconn.PgError
	var reply redis.Error
	var lookup *net.DNSError
	var op *net.OpError
	switch {
	case errors.Is(err, errPanic):
		return "panic"
	case errors.Is(err, store.ErrNoPartition):
		return "the partition of a current day is missing"
	case errors.As(err, &database):
		return "PostgreSQL error " + database.Code
	case errors.As(err, &reply):
		// Only the code of an error reply, such as OOM or NOGROUP: the first
		// word, when it is all capital letters.
		code, _, _ := strings.Cut(reply.Error(), " ")
		if code == "" || strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
			return "error reply"
		}
		return "error reply " + code
	case errors.As(err, &lookup):
		return "DNS lookup failed"
	case errors.As(err, &op):
		var call *os.SyscallError
		switch {
		case op.Timeout():
			return op.Op + ": timeout"
		case errors.As(op.Err, &call):
			return op.Op + ": " + call.Error()
		}
		return op.Op + " failed"
	case errors.Is(err, redis.ErrPoolTimeout):
		return "connection pool timeout"
	case errors.Is(err, context.DeadlineExceeded):
		return "time limit exceeded"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "connection closed"
	}
	// The type of the innermost error says what it was, without its text.
	for errors.Unwrap(err) != nil {
		err = errors.Unwrap(err)
	}
	return fmt.Sprintf("other error (%T)", err)
}
