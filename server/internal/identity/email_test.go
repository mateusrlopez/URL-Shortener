package identity

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// The link and the address are what a mail program reads.
func TestVerificationMessage(t *testing.T) {
	in := newInstance(t, nil)
	in.signUp(t, "person+tag@example.com", password)
	got := in.smtp.next(t)

	msg, err := mail.ReadMessage(strings.NewReader(got.data))
	if err != nil {
		t.Fatalf("parse the message: %v", err)
	}
	for header, want := range map[string]string{
		"From":         "<no-reply@app.localhost>",
		"To":           "<person+tag@example.com>",
		"Subject":      "Verify your email",
		"Content-Type": "text/plain; charset=utf-8",
	} {
		if got := msg.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	if _, err := msg.Header.Date(); err != nil {
		t.Errorf("Date: %v", err)
	}
	// 32 random bytes in base64.
	if token := tokenOf(t, got); len(token) != 43 {
		t.Errorf("token of %d characters", len(token))
	}
}

// User input cannot add a header, even if a bad address got this far.
func TestMessageRefusesLineBreaks(t *testing.T) {
	s := &mailer{from: "no-reply@app.localhost"}
	for _, value := range []string{"a@example.com\r\nBcc: b@example.com", "a@example.com\nX: y", "a@example.com\r"} {
		if _, err := s.compose(value, "subject", "body"); err == nil {
			t.Errorf("compose to %q succeeded", value)
		}
		if _, err := s.compose("a@example.com", value, "body"); err == nil {
			t.Errorf("compose with the subject %q succeeded", value)
		}
	}
}

// AC-AUT-02: a failure to send never fails the request, and the account is
// there for a resend.
func TestSendingFailures(t *testing.T) {
	const email = "recognizable-recipient@example.com"
	tests := map[string]struct {
		smtp func(*smtpServer)
		// refused closes the server before the request.
		refused bool
		reason  string
	}{
		"refused":     {refused: true, reason: "connection refused"},
		"error reply": {smtp: func(s *smtpServer) { s.rejectRecipient = true }, reason: "SMTP reply 550"},
		"stuck":       {smtp: func(s *smtpServer) { s.stuck = true }, reason: "timeout"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			in := newInstance(t, test.smtp)
			if test.smtp != nil && test.reason == "timeout" {
				in.module.mailer.stepTimeout = 100 * time.Millisecond
			}
			if test.refused {
				_ = in.smtp.listener.Close()
			}

			wantStatus(t, in.signUp(t, email, password), http.StatusAccepted)
			// Sends what is queued. Each step has its own limit, so even a
			// stuck server fails long before the whole delivery would.
			start := time.Now()
			in.module.Close(t.Context())
			if elapsed := time.Since(start); elapsed > promptly {
				t.Errorf("sending took %s, want it ended by the limit of the step", elapsed)
			}

			if n := in.count(t, "SELECT count(*) FROM users"); n != 1 {
				t.Errorf("accounts = %d, want 1", n)
			}
			logs := in.logs.String()
			for _, want := range []string{`"msg":"email not sent"`, `"reason":"` + test.reason + `"`} {
				if !strings.Contains(logs, want) {
					t.Errorf("log lacks %s: %s", want, logs)
				}
			}
			noSecrets(t, logs, email)
		})
	}
}

// A network failure is named in the log, without the address of the server.
func TestNetworkFailureReasons(t *testing.T) {
	for want, err := range map[string]error{
		"name lookup failed":    &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "mailpit"}},
		"network error on read": &net.OpError{Op: "read", Err: errors.New("reset by peer")},
	} {
		if got := reason(err); got != want {
			t.Errorf("reason(%v) = %q, want %q", err, got, want)
		}
	}
}

// AC-AUT-03: no response waits for the SMTP server, whatever the state of the
// account, so that sending takes no part in the response time.
func TestResponsesDoNotWaitForEmail(t *testing.T) {
	in := newInstance(t, func(s *smtpServer) { s.stuck = true })
	// Longer than the test: a request that sends waits for the whole delivery.
	in.module.mailer.stepTimeout = time.Hour
	const unverified, verified = "unverified@example.com", "verified@example.com"
	promptStatus := func(name string, call func() response) {
		t.Helper()
		start := time.Now()
		wantStatus(t, call(), http.StatusAccepted)
		if elapsed := time.Since(start); elapsed > promptly {
			t.Errorf("%s took %s: it waits for the email", name, elapsed)
		}
	}

	promptStatus("sign-up, new", func() response { return in.signUp(t, unverified, password) })
	promptStatus("sign-up, new", func() response { return in.signUp(t, verified, password) })
	if _, err := in.pool.Exec(t.Context(), "UPDATE users SET verified_at = now() WHERE email = $1", verified); err != nil {
		t.Fatalf("verify the account: %v", err)
	}
	promptStatus("sign-up, unverified", func() response { return in.signUp(t, unverified, password) })
	promptStatus("sign-up, verified", func() response { return in.signUp(t, verified, password) })
	for _, email := range []string{unverified, verified, "unknown@example.com"} {
		promptStatus("resend to "+email, func() response { return in.resend(t, email) })
	}
}

// AC-OPS-07: the signal that starts a shutdown cancels the context that the
// module was registered with. Email still waits for Close, which sends it.
func TestEmailSurvivesTheShutdownSignal(t *testing.T) {
	db := testkit.Postgres(t)
	ctx, signal := context.WithCancel(t.Context())
	in := newInstanceWith(ctx, t, db.DSN, newSMTPServer(t, nil))
	signal()

	wantStatus(t, in.signUp(t, "person@example.com", password), http.StatusAccepted)
	in.module.Close(t.Context())

	if got := len(in.smtp.messages); got != 1 {
		t.Errorf("messages sent = %d, want 1: %s", got, in.logs)
	}
}

// A request whose client left is recorded as 499, and not as a server error.
func TestClientThatLeaves(t *testing.T) {
	in := newInstance(t, nil)
	for range maxHashing {
		in.module.hasher.slots <- struct{}{}
	}
	gone, leave := context.WithCancel(t.Context())
	leave()
	for name, call := range map[string]func(http.ResponseWriter, *http.Request){
		"sign-up": in.module.SignUp,
		"resend":  in.module.ResendVerification,
		"verify":  in.module.VerifyEmail,
		"login":   in.module.LogIn,
	} {
		body := `{"firstName":"Ana","lastName":"Lima","email":"person@example.com","password":"` + password + `","token":"x"}`
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(gone, http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		call(rec, req)
		if rec.Code != 499 {
			t.Errorf("%s of a client that left = %d %s, want 499", name, rec.Code, rec.Body)
		}
	}
	if logs := in.logs.String(); strings.Contains(logs, `"level":"ERROR"`) {
		t.Errorf("logged as an error: %s", logs)
	}
}

// A slow server, within the limit of each step, still gets the message.
func TestSlowServer(t *testing.T) {
	in := newInstance(t, func(s *smtpServer) { s.delay = 20 * time.Millisecond })
	wantStatus(t, in.signUp(t, "person@example.com", password), http.StatusAccepted)
	in.smtp.nextToken(t, "person@example.com")
}

// The queue and the workers are bounded: what does not fit is dropped, and the
// request succeeds. Closing drops what a stuck server holds up.
func TestQueueFullAndShutdown(t *testing.T) {
	const email = "recognizable-recipient@example.com"
	in := newInstance(t, func(s *smtpServer) { s.stuck = true })
	// Longer than the test, so that only Close ends a delivery.
	in.module.mailer.stepTimeout = time.Hour
	wantStatus(t, in.signUp(t, email, password), http.StatusAccepted)
	for range queueSize + senders {
		in.module.enqueue(t.Context(), message{kind: accountExistsMessage, to: email})
	}

	wantStatus(t, in.signUp(t, email, password), http.StatusAccepted)
	if !strings.Contains(in.logs.String(), `"msg":"email dropped"`) {
		t.Errorf("no drop in the log: %s", in.logs)
	}

	expired, cancel := context.WithCancel(t.Context())
	cancel()
	closed := make(chan struct{})
	go func() {
		in.module.Close(expired)
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(waitLimit):
		t.Fatal("Close hangs on a stuck server")
	}
	if !strings.Contains(in.logs.String(), `"msg":"pending email dropped on shutdown"`) {
		t.Errorf("no report of the dropped email: %s", in.logs)
	}
	// A request that outlives the module does not panic.
	wantStatus(t, in.signUp(t, email, password), http.StatusAccepted)
	in.module.Close(t.Context())
	noSecrets(t, in.logs.String(), email)
}

// Close sends what is queued when there is time.
func TestCloseSendsPendingEmail(t *testing.T) {
	in := newInstance(t, func(s *smtpServer) { s.delay = 5 * time.Millisecond })
	for range 10 {
		in.module.enqueue(t.Context(), message{kind: accountExistsMessage, to: "person@example.com"})
	}
	in.module.Close(t.Context())
	if got := len(in.smtp.messages); got != 10 {
		t.Errorf("messages sent = %d, want 10", got)
	}
}

// noSecrets checks that the log has no password, address, link or client IP.
func noSecrets(t *testing.T, logs string, values ...string) {
	t.Helper()
	ip := net.IPv4(127, 0, 0, 1).String()
	for _, value := range append(values, password, "recognizable", firstName, lastName, "@example.com", "#token=", ip) {
		if strings.Contains(logs, value) {
			t.Errorf("the log has %q: %s", value, logs)
		}
	}
}
