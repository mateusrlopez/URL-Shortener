package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/identity/internal/db"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
)

const (
	// verificationTTL is how long a verification link works (AC-AUT-02).
	verificationTTL = 24 * time.Hour
	// verifyPath is the page of the web application that confirms an email.
	// The token goes in the fragment, which browsers never send to a server.
	verifyPath = "/verify-email#token="
	// recoveryTTL is how long a recovery link works (AC-AUT-09).
	recoveryTTL = 30 * time.Minute
	// resetPath is the page of the web application that sets a new password.
	resetPath = "/reset-password#token="
	// tokenBytes of randomness make a token.
	tokenBytes = 32
	// smtpStepTimeout limits each step of the conversation with the server.
	smtpStepTimeout = 5 * time.Second
	// deliveryTimeout limits one message as a whole.
	deliveryTimeout = 30 * time.Second
)

// tokenPurpose is what a token is for, the purpose column of email_tokens.
type tokenPurpose string

const (
	purposeVerification tokenPurpose = "verification"
	purposeRecovery     tokenPurpose = "password_recovery"
)

type messageKind int

const (
	verificationMessage messageKind = iota
	accountExistsMessage
	recoveryMessage
)

// message is an email waiting to be sent. The token of a link is only created
// when it is sent.
type message struct {
	kind   messageKind
	userID pgtype.UUID
	to     string
	// firstName is the one stored in the account, which the body greets
	// (AC-AUT-18). Never one that a request has typed.
	firstName string
}

// enqueue never fails a request: a message that does not fit is lost, and the
// person asks for another.
func (m *Module) enqueue(ctx context.Context, msg message) {
	if !m.outbox.add(msg) {
		m.logger.WarnContext(ctx, "email dropped", "reason", "the queue is full or closed")
	}
}

// clock is the time of the tokens, with the precision that PostgreSQL keeps.
func (m *Module) clock() time.Time { return m.now().UTC().Truncate(time.Microsecond) }

// deliver runs in a worker. It logs no address, token or link.
func (m *Module) deliver(ctx context.Context, msg message) {
	ctx, cancel := context.WithTimeout(ctx, deliveryTimeout)
	defer cancel()

	subject := "You already have an account"
	body := "Someone tried to sign up with this email address, which already has an account.\n" +
		"Nothing was changed. If it was not you, ignore this message.\n"
	switch msg.kind {
	case accountExistsMessage:
	case recoveryMessage:
		token, err := m.newToken(ctx, msg.userID, purposeRecovery, recoveryTTL)
		if err != nil {
			m.logger.Error("email not sent", "step", "store the token", "reason", reason(err))
			return
		}
		subject = "Reset your password"
		body = "Open this link to choose a new password:\n\n" +
			m.appURL + resetPath + token + "\n\n" +
			"The link works once and expires in 30 minutes.\n" +
			"If you did not ask for it, ignore this message: your password is unchanged.\n"
	case verificationMessage:
		token, err := m.newToken(ctx, msg.userID, purposeVerification, verificationTTL)
		if errors.Is(err, errAlreadyVerified) {
			m.logger.Debug("email not needed", "reason", "the account was verified while it waited")
			return
		}
		if err != nil {
			m.logger.Error("email not sent", "step", "store the token", "reason", reason(err))
			return
		}
		subject = "Verify your email"
		body = "Open this link to verify your email address:\n\n" +
			m.appURL + verifyPath + token + "\n\n" +
			"The link works once and expires in 24 hours.\n" +
			"If you did not sign up, ignore this message.\n"
	}
	body = "Hi " + msg.firstName + ",\n\n" + body
	if err := m.mailer.send(ctx, msg.to, subject, body); err != nil {
		m.logger.Error("email not sent", "step", "send", "reason", reason(err))
		return
	}
	m.logger.Debug("email sent")
}

// errAlreadyVerified is a verification token that was not created, because the
// account needs none.
var errAlreadyVerified = errors.New("the account is already verified")

// newToken creates a token and stores its hash. The earlier tokens of the
// account with the same purpose stop working. A verification token of a
// verified account is errAlreadyVerified.
func (m *Module) newToken(ctx context.Context, userID pgtype.UUID, purpose tokenPurpose, ttl time.Duration) (string, error) {
	random := make([]byte, tokenBytes)
	// Never fails: it ends the program instead.
	_, _ = rand.Read(random)
	token := base64.RawURLEncoding.EncodeToString(random)
	hash := sha256.Sum256([]byte(token))
	expiresAt := m.clock().Add(ttl)
	var written int64
	var err error
	if purpose == purposeRecovery {
		written, err = m.queries.ReplaceRecoveryToken(ctx, db.ReplaceRecoveryTokenParams{
			Hash: hash[:], UserID: userID, ExpiresAt: expiresAt,
		})
	} else {
		written, err = m.queries.ReplaceEmailToken(ctx, db.ReplaceEmailTokenParams{
			Hash: hash[:], UserID: userID, Purpose: string(purpose), ExpiresAt: expiresAt,
		})
	}
	// Only the condition on a verification token leaves no row: accounts are
	// never deleted.
	if err == nil && written == 0 {
		err = errAlreadyVerified
	}
	return token, err
}

// mailer sends plain text over SMTP, without authentication or TLS: the only
// server is Mailpit, in the local environment.
type mailer struct {
	addr, from  string
	stepTimeout time.Duration
}

func newMailer(cfg config.Mail) *mailer {
	return &mailer{addr: cfg.SMTPAddr, from: cfg.From, stepTimeout: smtpStepTimeout}
}

// send delivers one message. It ends when ctx is done, and each step of the
// conversation has its own limit.
func (s *mailer) send(ctx context.Context, to, subject, body string) error {
	content, err := s.compose(to, subject, body)
	if err != nil {
		return err
	}

	dialer := net.Dialer{Timeout: s.stepTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", s.addr)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	step := func(run func() error) error {
		if err := conn.SetDeadline(time.Now().Add(s.stepTimeout)); err != nil {
			return errors.Join(ctx.Err(), err)
		}
		if err := run(); err != nil {
			// Once ctx is done the connection is closed, and that is why.
			return errors.Join(ctx.Err(), err)
		}
		return nil
	}

	host, _, err := net.SplitHostPort(s.addr)
	if err != nil {
		return err
	}
	var client *smtp.Client
	var data io.WriteCloser
	for _, run := range []func() error{
		func() (err error) { client, err = smtp.NewClient(conn, host); return err },
		func() error { return client.Hello("localhost") },
		func() error { return client.Mail(s.from) },
		func() error { return client.Rcpt(to) },
		func() (err error) { data, err = client.Data(); return err },
		func() error { _, err := data.Write(content); return err },
		// The server answers for the message here.
		func() error { return data.Close() },
	} {
		if err := step(run); err != nil {
			return err
		}
	}
	// The message is accepted: a failure to say goodbye changes nothing.
	_ = step(func() error { return client.Quit() })
	return nil
}

var errHeaderInjection = errors.New("a header value has a line break")

// compose builds the message. The addresses are validated before they get
// here, and a line break is refused again, so that nothing adds a header.
func (s *mailer) compose(to, subject, body string) ([]byte, error) {
	for _, value := range []string{s.from, to, subject} {
		if strings.ContainsAny(value, "\r\n") {
			return nil, errHeaderInjection
		}
	}
	_, domain, _ := strings.Cut(s.from, "@")
	var b strings.Builder
	for _, header := range [][2]string{
		{"From", (&netmail.Address{Address: s.from}).String()},
		{"To", (&netmail.Address{Address: to}).String()},
		{"Subject", subject},
		{"Date", time.Now().UTC().Format(time.RFC1123Z)},
		{"Message-ID", "<" + rand.Text() + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
	} {
		b.WriteString(header[0] + ": " + header[1] + "\n")
	}
	// A name can bring characters outside ASCII. Quoted-printable carries them
	// through any server, with or without 8BITMIME. A body in ASCII goes as it
	// is.
	if isASCII(body) {
		b.WriteString("\n" + body)
	} else {
		b.WriteString("Content-Transfer-Encoding: quoted-printable\n\n")
		encoder := quotedprintable.NewWriter(&b)
		// A strings.Builder never fails a write.
		_, _ = io.WriteString(encoder, body)
		_ = encoder.Close()
	}
	// The writer of the data turns the line endings into CRLF.
	return []byte(b.String()), nil
}

func isASCII(value string) bool {
	for i := range len(value) {
		if value[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// reason describes err for the log in words that cannot hold an address, a
// password or a token: the text of an error from PostgreSQL or from the SMTP
// server may quote what was sent to it.
func reason(err error) string {
	var pg *pgconn.PgError
	var reply *textproto.Error
	var network net.Error
	var lookup *net.DNSError
	var operation *net.OpError
	switch {
	case errors.Is(err, errBusy):
		return "too many password computations"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded),
		errors.As(err, &network) && network.Timeout():
		return "timeout"
	case errors.As(err, &pg):
		return "database error, SQLSTATE " + pg.Code
	case errors.As(err, &reply):
		return "SMTP reply " + strconv.Itoa(reply.Code)
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "connection closed"
	case errors.As(err, &lookup):
		return "name lookup failed"
	case errors.As(err, &operation):
		return "network error on " + operation.Op
	default:
		return fmt.Sprintf("error of type %T", err)
	}
}
