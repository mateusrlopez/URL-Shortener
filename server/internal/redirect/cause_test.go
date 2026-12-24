package redirect

import (
	"context"
	"io"
	"net"
	"os"
	"syscall"
	"testing"

	"github.com/redis/go-redis/v9"
)

// The causes that an outage gives are told apart, without addresses.
func TestCause(t *testing.T) {
	t.Parallel()
	addr := &net.TCPAddr{IP: net.IPv4(10, 1, 2, 3), Port: 6379}
	for want, err := range map[string]error{
		"DNS lookup: no such host":          &net.OpError{Op: "dial", Err: &net.DNSError{IsNotFound: true}},
		"DNS lookup: timeout":               &net.DNSError{IsTimeout: true},
		"dial: connect: connection refused": &net.OpError{Op: "dial", Addr: addr, Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)},
		"read: timeout":                     &net.OpError{Op: "read", Addr: addr, Err: os.ErrDeadlineExceeded},
		"connection pool timeout":           redis.ErrPoolTimeout,
		"time limit exceeded":               context.DeadlineExceeded,
		"connection closed":                 io.EOF,
		"error reply LOADING":               replyError("LOADING Redis is loading the dataset in memory"),
	} {
		if got := cause(err); got != want {
			t.Errorf("cause = %q, want %q", got, want)
		}
	}
}
