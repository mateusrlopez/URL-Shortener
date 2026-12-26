package identity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/httpserver"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/observability"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/postgres"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/ratelimit"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/redis"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

const (
	appURL = "http://app.localhost:8130"
	// password is recognizable wherever it leaks.
	password = "Zq9 recognizable password 7Pw"
	// testJWTSecret is shared by the instances of a test, as by the real ones.
	testJWTSecret = "Kv3 recognizable signing secret 8Tm"
	// waitLimit only stops a broken test from hanging. No test waits for it.
	waitLimit = 30 * time.Second
	// promptly is far more than what a request or a canceled step takes, and
	// well below deliveryTimeout, which would otherwise end a stuck delivery
	// and hide that nothing else did.
	promptly = 10 * time.Second
)

const (
	signUpPath    = "/api/v1/auth/signup"
	verifyPathAPI = "/api/v1/auth/verify-email"
	resendPath    = "/api/v1/auth/resend-verification"
	namePath      = "/api/v1/account/name"
)

// The names of the accounts that a test does not care about, recognizable
// wherever they leak.
const (
	firstName = "Grimhilde"
	lastName  = "Oddvarsson"
)

// received is a message that the SMTP server accepted.
type received struct{ to, data string }

// smtpServer is a small SMTP server. Its behavior is set before the first
// connection.
type smtpServer struct {
	listener net.Listener
	messages chan received
	// stuck accepts connections and never says anything.
	stuck bool
	// rejectRecipient answers RCPT with an error that quotes the address.
	rejectRecipient bool
	// eightBit announces 8BITMIME.
	eightBit bool
	// delay comes before every reply.
	delay time.Duration

	mu    sync.Mutex
	conns []net.Conn
}

func newSMTPServer(t testing.TB, set func(*smtpServer)) *smtpServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &smtpServer{listener: listener, messages: make(chan received, 1000)}
	if set != nil {
		set(s)
	}
	var serving sync.WaitGroup
	serving.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, conn)
			s.mu.Unlock()
			if !s.stuck {
				serving.Go(func() { s.serve(conn) })
			}
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		s.mu.Lock()
		for _, conn := range s.conns {
			_ = conn.Close()
		}
		s.mu.Unlock()
		serving.Wait()
	})
	return s
}

func (s *smtpServer) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	in := textproto.NewReader(bufio.NewReader(conn))
	reply := func(line string) {
		time.Sleep(s.delay)
		_, _ = io.WriteString(conn, line+"\r\n")
	}
	reply("220 test ready")
	var to string
	for {
		line, err := in.ReadLine()
		if err != nil {
			return
		}
		command, argument, _ := strings.Cut(line, " ")
		switch strings.ToUpper(command) {
		case "EHLO":
			if s.eightBit {
				reply("250-test\r\n250 8BITMIME")
				continue
			}
			reply("250 ok")
		case "RCPT":
			to = strings.Trim(strings.TrimPrefix(argument, "TO:"), "<>")
			if s.rejectRecipient {
				reply("550 no such user " + to)
				continue
			}
			reply("250 ok")
		case "DATA":
			reply("354 go on")
			data, err := in.ReadDotBytes()
			if err != nil {
				return
			}
			s.messages <- received{to: to, data: string(data)}
			reply("250 ok")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}

// next waits for a message.
func (s *smtpServer) next(t testing.TB) received {
	t.Helper()
	select {
	case msg := <-s.messages:
		return msg
	case <-time.After(waitLimit):
		t.Fatal("no email arrived")
		return received{}
	}
}

var linkPattern = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(appURL) + `/verify-email#token=([A-Za-z0-9_-]+)$`)

// nextToken waits for a verification email to address and returns its token.
func (s *smtpServer) nextToken(t testing.TB, address string) string {
	t.Helper()
	msg := s.next(t)
	if msg.to != address {
		t.Fatalf("email to %q, want %q", msg.to, address)
	}
	return tokenOf(t, msg)
}

func tokenOf(t testing.TB, msg received) string {
	t.Helper()
	found := linkPattern.FindStringSubmatch(msg.data)
	if found == nil {
		t.Fatalf("no verification link in %q", msg.data)
	}
	return found[1]
}

// logBuffer collects the log of the handlers and the workers.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Set(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// issued is the time of the clock when a test starts.
var issued = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

// instance is the module on a real mux, served over HTTP.
type instance struct {
	module *Module
	server *httptest.Server
	smtp   *smtpServer
	logs   *logBuffer
	clock  *testClock
	// pool reads the database that the module uses.
	pool *pgxpool.Pool
}

func newInstance(t testing.TB, smtp func(*smtpServer)) *instance {
	t.Helper()
	db := testkit.Postgres(t)
	in := newInstanceOn(t, db.DSN, newSMTPServer(t, smtp))
	in.pool = db.Pool
	return in
}

func newInstanceOn(t testing.TB, dsn string, smtp *smtpServer) *instance {
	t.Helper()
	return newInstanceWith(t.Context(), t, dsn, smtp)
}

// newInstanceWith registers the module with ctx, as the server does with the
// context that a signal cancels.
func newInstanceWith(ctx context.Context, t testing.TB, dsn string, smtp *smtpServer, limiter ...Limiter) *instance {
	t.Helper()
	// The management pool, as the server creates it.
	pool, err := postgres.NewPool(ctx, config.NewSecret(dsn),
		config.Pool{MaxConns: 10, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)

	in := &instance{smtp: smtp, logs: &logBuffer{}, clock: &testClock{now: issued}}
	logger := observability.NewLogger(in.logs, -4) // debug
	mux := http.NewServeMux()
	httpserver.RegisterHealth(mux, &httpserver.Readiness{})
	in.module = Register(ctx, mux, pool, logger, appURL,
		config.Mail{SMTPAddr: smtp.listener.Addr().String(), From: "no-reply@app.localhost"},
		config.NewSecret(testJWTSecret), limitOf(t, logger, limiter)) //nolint:contextcheck // The testkit bounds its own steps.
	in.module.now = in.clock.Now
	// Tests share the machine: no request gives up for lack of time.
	in.module.hasher.wait = waitLimit
	// Runs before the pool closes. The context is done, so that a test with a
	// stuck server does not wait for what is still queued.
	t.Cleanup(func() {
		done, cancel := context.WithCancel(ctx)
		cancel()
		in.module.Close(done)
	})

	in.server = httptest.NewServer(httpserver.Instrument(RefuseOtherOrigins(mux), logger, observability.NewMetrics()))
	t.Cleanup(in.server.Close)
	return in
}

// limitOf is the limiter of a test that gives one, and otherwise one that
// counts in a real redis-state with a limit that no test reaches.
func limitOf(t testing.TB, logger *slog.Logger, given []Limiter) Limiter {
	t.Helper()
	if len(given) > 0 {
		return given[0]
	}
	client := redis.NewClient(config.Redis{Addr: testkit.RedisState(t).Addr, PoolSize: 5, Timeout: time.Second})
	t.Cleanup(func() { _ = client.Close() })
	return ratelimit.New(client, time.Second, 10_000, logger).With(ratelimit.Rule{Limit: 10_000, Window: time.Minute})
}

type response struct {
	status int
	header http.Header
	body   string
}

// send is safe to call from any goroutine.
func (in *instance) send(t testing.TB, method, path, body string) response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, in.server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Errorf("new request: %v", err)
		return response{}
	}
	req.Host = "app.localhost:8130"
	req.Header.Set("Content-Type", "application/json")
	resp, err := in.server.Client().Do(req)
	if err != nil {
		t.Errorf("%s %s: %v", method, path, err)
		return response{}
	}
	defer func() { _ = resp.Body.Close() }()
	content, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Errorf("read the body: %v", err)
	}
	return response{resp.StatusCode, resp.Header, string(content)}
}

func jsonBody(t testing.TB, fields map[string]any) string {
	t.Helper()
	b, err := json.Marshal(fields)
	if err != nil {
		t.Errorf("marshal: %v", err)
	}
	return string(b)
}

func (in *instance) signUp(t testing.TB, email, password string) response {
	t.Helper()
	return in.signUpAs(t, firstName, lastName, email, password)
}

func (in *instance) signUpAs(t testing.TB, first, last, email, password string) response {
	t.Helper()
	return in.send(t, http.MethodPost, signUpPath, jsonBody(t, map[string]any{
		"firstName": first, "lastName": last, "email": email, "password": password,
	}))
}

func (in *instance) changeName(t testing.TB, access *http.Cookie, first, last string) response {
	t.Helper()
	return in.do(t, http.MethodPut, namePath, jsonBody(t, map[string]any{"firstName": first, "lastName": last}),
		map[string]string{"Content-Type": "application/json"}, access)
}

func (in *instance) resend(t testing.TB, email string) response {
	t.Helper()
	return in.send(t, http.MethodPost, resendPath, jsonBody(t, map[string]any{"email": email}))
}

func (in *instance) verify(t testing.TB, token string) response {
	t.Helper()
	return in.send(t, http.MethodPost, verifyPathAPI, jsonBody(t, map[string]any{"token": token}))
}

// wantProblem checks that got is the error of the contract.
func wantProblem(t testing.TB, got response, status int, code problem.ProblemCode, fields ...problem.FieldError) {
	t.Helper()
	if got.status != status {
		t.Errorf("status = %d %s, want %d", got.status, got.body, status)
	}
	if ct := got.header.Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}
	var p problem.Problem
	if err := json.Unmarshal([]byte(got.body), &p); err != nil {
		t.Errorf("body %q: %v", got.body, err)
		return
	}
	if p.Code != code || p.Status != status || p.Title == "" {
		t.Errorf("problem = %s, want code %s", got.body, code)
	}
	var found []problem.FieldError
	if p.Errors != nil {
		found = *p.Errors
	}
	if len(found) != len(fields) {
		t.Errorf("errors = %+v, want %+v", found, fields)
		return
	}
	for i := range fields {
		if found[i] != fields[i] {
			t.Errorf("errors = %+v, want %+v", found, fields)
		}
	}
}

func wantStatus(t testing.TB, got response, status int) {
	t.Helper()
	if got.status != status {
		t.Errorf("status = %d %s, want %d", got.status, got.body, status)
	}
}

// visible is everything a response shows, without the date.
func visible(r response) string {
	header := r.header.Clone()
	header.Del("Date")
	var b strings.Builder
	_ = header.Write(&b)
	return http.StatusText(r.status) + "\n" + b.String() + "\n" + r.body
}

func (in *instance) count(t testing.TB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := in.pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func (in *instance) text(t testing.TB, query string, args ...any) string {
	t.Helper()
	var s string
	if err := in.pool.QueryRow(t.Context(), query, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return s
}

// noMoreEmail stops the module, which sends what is queued, and checks that
// nothing else arrives.
func (in *instance) noMoreEmail(t testing.TB) {
	t.Helper()
	in.module.Close(t.Context())
	select {
	case msg := <-in.smtp.messages:
		t.Errorf("unexpected email to %s: %q", msg.to, msg.data)
	default:
	}
}

// refusing refuses every request, with this wait.
type refusing time.Duration

func (r refusing) Allow(context.Context, string, string) (time.Duration, bool) {
	return time.Duration(r), false
}
