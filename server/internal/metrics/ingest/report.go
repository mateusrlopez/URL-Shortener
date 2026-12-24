package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// reportEvery is the least time between two lines about failures to publish.
const reportEvery = 10 * time.Second

// report writes why publishing fails without a line for each batch, as that of
// package redirect does: the first failure at once, and then at most one every
// reportEvery, with the number left out since the last. Only the publishing
// goroutine uses it.
type report struct {
	last    time.Time
	omitted int
}

func (r *report) log(ctx context.Context, logger *slog.Logger, err error) {
	now := time.Now()
	if !r.last.IsZero() && now.Sub(r.last) < reportEvery {
		r.omitted++
		return
	}
	logger.WarnContext(ctx, "events not published", "cause", cause(err), "omitted", r.omitted)
	r.last, r.omitted = now, 0
}

// cause says why a call to redis-state failed, in words that are safe to log.
// The text of the error is never used: an error reply may quote the arguments,
// which hold referrers, user agents and addresses, and network errors name
// addresses.
func cause(err error) string {
	var reply redis.Error
	var lookup *net.DNSError
	var op *net.OpError
	switch {
	case errors.As(err, &reply):
		// Only the code of an error reply, such as OOM or LOADING: the first
		// word, when it is all capital letters.
		code, _, _ := strings.Cut(reply.Error(), " ")
		if code == "" || strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
			return "error reply"
		}
		return "error reply " + code
	case errors.Is(err, errAbandoned):
		return "shutdown time limit exceeded"
	case errors.As(err, &lookup):
		switch {
		case lookup.IsNotFound:
			return "DNS lookup: no such host"
		case lookup.IsTimeout:
			return "DNS lookup: timeout"
		}
		return "DNS lookup failed"
	case errors.As(err, &op):
		var call *os.SyscallError
		switch {
		case op.Timeout():
			return op.Op + ": timeout"
		case errors.As(op.Err, &call):
			// The name of the system call and its error number.
			return op.Op + ": " + call.Error()
		}
		return op.Op + " failed"
	case errors.Is(err, redis.ErrPoolTimeout):
		return "connection pool timeout"
	case errors.Is(err, context.DeadlineExceeded):
		return "time limit exceeded"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "connection closed"
	}
	return fmt.Sprintf("other error (%T)", err)
}
