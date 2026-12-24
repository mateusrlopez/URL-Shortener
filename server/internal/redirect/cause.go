package redirect

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"github.com/redis/go-redis/v9"
)

// cause says why a call to Redis failed, in words that are safe to log. The
// text of the error itself is never used: an error reply may quote the
// arguments of the command, which hold the address and the destination, a reply
// that cannot be read is quoted by go-redis, and network errors name addresses.
func cause(err error) string {
	var reply redis.Error
	var lookup *net.DNSError
	var op *net.OpError
	switch {
	case errors.As(err, &reply):
		return replyCause(reply.Error())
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

// replyCause keeps of an error reply only its code, such as LOADING or NOAUTH:
// the first word, when it is all capital letters.
func replyCause(reply string) string {
	code, _, _ := strings.Cut(reply, " ")
	if code == "" || strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return "error reply"
	}
	return "error reply " + code
}
