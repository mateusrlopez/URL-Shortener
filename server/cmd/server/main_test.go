package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// runMainVar makes the test binary run main instead of the tests, so that the
// real program can be tested as a process, signals and exit code included.
const runMainVar = "SERVER_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainVar) != "" {
		main() // exits
	}
	os.Exit(m.Run())
}

type process struct {
	t   *testing.T
	cmd *exec.Cmd
	// lines carries the log, one record at a time.
	lines chan string
	// exited is closed once the process is gone and waitErr is set.
	exited  chan struct{}
	waitErr error
	stderr  bytes.Buffer
}

// startProcess runs the server on free ports and returns its public address.
func startProcess(t *testing.T, shutdownTimeout string) (*process, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*waitLimit)
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Env = []string{
		runMainVar + "=1",
		"HTTP_ADDR=127.0.0.1:0",
		"METRICS_ADDR=127.0.0.1:0",
		"SHUTDOWN_TIMEOUT=" + shutdownTimeout,
		"DATABASE_URL=" + downDatabase,
		"REDIS_CACHE_ADDR=" + downRedis,
		"REDIS_STATE_ADDR=" + downRedis,
		"JWT_SECRET=" + testJWTSecret,
		"BLOCKLIST_FILE=" + emptyBlocklist(t),
		// The race detector otherwise waits 1 s before every exit.
		"GORACE=atexit_sleep_ms=0",
	}
	p := &process{t: t, cmd: cmd, lines: make(chan string, 100), exited: make(chan struct{})}
	cmd.Stderr = &p.stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("start: %v", err)
	}
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			p.lines <- scanner.Text()
		}
		close(p.lines)
		p.waitErr = cmd.Wait()
		close(p.exited)
	}()
	t.Cleanup(func() {
		cancel() // kills the process if it is still running
		receive(t, p.exited)
		if t.Failed() && p.stderr.Len() > 0 {
			t.Logf("stderr: %s", &p.stderr)
		}
	})

	addr, _ := p.waitLog("server started")["http_addr"].(string)
	return p, addr
}

// waitLog reads the log until the record with the message msg.
func (p *process) waitLog(msg string) map[string]any {
	p.t.Helper()
	timeout := time.After(waitLimit)
	for {
		select {
		case line, ok := <-p.lines:
			if !ok {
				p.t.Fatalf("the process ended without logging %q", msg)
			}
			var record map[string]any
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				p.t.Fatalf("log line is not JSON: %v: %s", err, line)
			}
			if record["msg"] == msg {
				return record
			}
		case <-timeout:
			p.t.Fatalf("no %q in the log", msg)
		}
	}
}

func (p *process) signal(sig os.Signal) {
	p.t.Helper()
	if err := p.cmd.Process.Signal(sig); err != nil && !errors.Is(err, os.ErrProcessDone) {
		p.t.Fatalf("signal %v: %v", sig, err)
	}
}

// wait returns the state of the ended process.
func (p *process) wait() syscall.WaitStatus {
	p.t.Helper()
	select {
	case <-p.exited:
	case <-time.After(waitLimit / 2):
		// Shorter than the server's read timeout, which would otherwise end
		// the held request and let the process exit by itself.
		p.t.Fatal("the process did not exit")
	}
	var exit *exec.ExitError
	if p.waitErr != nil && !errors.As(p.waitErr, &exit) {
		p.t.Fatalf("wait: %v", p.waitErr)
	}
	status, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok {
		p.t.Fatal("no wait status")
	}
	return status
}

// holdRequest leaves a request in flight: it announces a body and does not
// send it, so the server cannot send the response until finish is called.
func holdRequest(p *process, addr string) net.Conn {
	p.t.Helper()
	conn, err := net.DialTimeout("tcp", addr, waitLimit)
	if err != nil {
		p.t.Fatalf("dial: %v", err)
	}
	p.t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(waitLimit)); err != nil {
		p.t.Fatalf("set deadline: %v", err)
	}
	if _, err := io.WriteString(conn, "GET /held HTTP/1.1\r\nHost: test\r\nContent-Length: 1\r\n\r\n"); err != nil {
		p.t.Fatalf("write request: %v", err)
	}
	// Logged when the handler returns: the server has the request.
	p.waitLog("request")
	return conn
}

// finish sends the missing body and reads the response.
func finish(t *testing.T, conn net.Conn) int {
	t.Helper()
	if _, err := io.WriteString(conn, "x"); err != nil {
		t.Fatalf("write body: %v", err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatalf("read body: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close body: %v", err)
	}
	return resp.StatusCode
}

// waitRefused returns once addr stops accepting connections. There is no
// event for that outside the process, so it dials until it is refused.
func waitRefused(t *testing.T, addr string) {
	t.Helper()
	for deadline := time.Now().Add(waitLimit / 2); time.Now().Before(deadline); {
		conn, err := net.DialTimeout("tcp", addr, waitLimit)
		if err != nil {
			return
		}
		_ = conn.Close()
	}
	t.Fatal("new connections are still accepted")
}

// The instance writes nothing outside its JSON log when Redis is down: the
// library's own lines are turned off.
func TestRedisDownWritesNoLibraryLines(t *testing.T) {
	p, addr := startProcess(t, "1m")
	client := &http.Client{Timeout: waitLimit}
	// A valid key, so that Redis is asked before the database, which is down.
	for range 3 {
		if code, _ := get(t, client, "http://"+addr+"/abcdefg"); code != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want 503", code)
		}
	}
	client.CloseIdleConnections()
	p.signal(syscall.SIGTERM)
	// Every line is checked to be JSON on the way.
	p.waitLog("shutdown complete")
	p.wait()
	if p.stderr.Len() > 0 {
		t.Errorf("stderr: %s", &p.stderr)
	}
}

// AC-OPS-07 (first half): after SIGTERM or SIGINT, the program finishes the
// in-flight request and exits with 0.
func TestProcessShutsDownGracefullyOnSignal(t *testing.T) {
	signals := map[string]os.Signal{
		"SIGTERM": syscall.SIGTERM,
		"SIGINT":  os.Interrupt,
	}
	for name, sig := range signals {
		t.Run(name, func(t *testing.T) {
			p, addr := startProcess(t, "1m")
			conn := holdRequest(p, addr)

			p.signal(sig)
			p.waitLog("shutting down")
			waitRefused(t, addr)

			if code := finish(t, conn); code != http.StatusNotFound {
				t.Errorf("in-flight request = %d, want 404", code)
			}
			p.waitLog("shutdown complete")
			if status := p.wait(); !status.Exited() || status.ExitStatus() != 0 {
				t.Errorf("process ended with %v, want exit code 0", p.cmd.ProcessState)
			}
		})
	}
}

// AC-OPS-07: a shutdown that exceeds its limit is a failure.
func TestProcessExitsNonZeroWhenShutdownTimesOut(t *testing.T) {
	p, addr := startProcess(t, "1ms")
	holdRequest(p, addr)

	p.signal(syscall.SIGTERM)

	p.waitLog("server failed")
	if status := p.wait(); !status.Exited() || status.ExitStatus() != 1 {
		t.Errorf("process ended with %v, want exit code 1", p.cmd.ProcessState)
	}
}

func TestProcessSecondSignalEndsTheDrain(t *testing.T) {
	p, addr := startProcess(t, "1m")
	holdRequest(p, addr)

	p.signal(syscall.SIGTERM)
	p.waitLog("shutting down")

	// The program restores the default behavior concurrently with the
	// shutdown, and nothing tells when it is done, so the signal is repeated.
	resend := time.NewTicker(10 * time.Millisecond)
	defer resend.Stop()
	giveUp := time.After(waitLimit / 2)
	for running := true; running; {
		p.signal(syscall.SIGTERM)
		select {
		case <-p.exited:
			running = false
		case <-resend.C:
		case <-giveUp:
			t.Fatal("a second signal did not end the process")
		}
	}

	if status := p.wait(); !status.Signaled() || status.Signal() != syscall.SIGTERM {
		t.Errorf("process ended with %v, want killed by SIGTERM", p.cmd.ProcessState)
	}
}
