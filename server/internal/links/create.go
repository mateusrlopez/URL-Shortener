package links

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

const (
	// maxBodyBytes is well above the largest valid body: a destination of 2,048
	// characters, each written as two escapes of 6 bytes.
	maxBodyBytes = 64 << 10
	// maxKeyAttempts bounds the retries after a collision. With 62^7 keys, even
	// two in a row are not expected.
	maxKeyAttempts = 5
	// statusClientClosedRequest records a request whose client left before the
	// answer, as in the identity module.
	statusClientClosedRequest = 499
)

// createRequest is the body of POST /links. The generated type is not used: it
// would refuse a bad expiresAt while decoding, which would be a 400 instead of
// a 422.
type createRequest struct {
	Destination *string `json:"destination"`
	// Nil when absent or null: the link then gets a random key.
	Alias     *string `json:"alias"`
	ExpiresAt *string `json:"expiresAt"`
}

// create answers POST /links, after RequireAccount. The account is checked
// before anything of the body (AC-LNK-01).
func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	account, ok := m.accounts.AccountID(r.Context())
	if !ok {
		m.fail(w, r, "read the account", errors.New("no account in the request"))
		return
	}
	verified, err := m.accounts.EmailVerified(r.Context(), account)
	if err != nil {
		m.fail(w, r, "check the verification", err)
		return
	}
	if !verified {
		writeProblem(w, http.StatusForbidden, problem.ProblemCodeEmailNotVerified, nil)
		return
	}

	body, ok := decode(w, r)
	if !ok {
		return
	}
	destination, expiresAt, fields := m.validate(body)
	if len(fields) > 0 {
		writeProblem(w, http.StatusUnprocessableEntity, problem.ProblemCodeValidationFailed, &fields)
		return
	}

	// A request with an alias never gets a key, whatever fails (AC-ALI-01).
	if body.Alias != nil {
		m.createAlias(w, r, ID(account.Bytes), strings.ToLower(*body.Alias), destination, expiresAt)
		return
	}
	key, link, err := m.createWithKey(r.Context(), ID(account.Bytes), destination, expiresAt)
	if err != nil {
		m.fail(w, r, "store the link", err)
		return
	}
	created := newLink(link, destination)
	created.Key = &key
	created.ShortUrl = m.shortURL + "/" + key
	writeLink(w, created)
}

// createAlias stores a link with the alias, which is valid and in lowercase,
// and answers. It tries once: an alias that is refused stays refused.
func (m *Module) createAlias(w http.ResponseWriter, r *http.Request, owner ID, alias, destination string, expiresAt *time.Time) {
	link, err := m.store.createAliasLink(r.Context(), owner, alias, destination, expiresAt, m.now())
	// The same answer for everyone, which says nothing about who holds the
	// alias or until when (AC-ALI-03).
	if errors.Is(err, errAliasUnavailable) {
		writeProblem(w, http.StatusConflict, problem.ProblemCodeAliasUnavailable, nil)
		return
	}
	if err != nil {
		m.fail(w, r, "store the link", err)
		return
	}
	created := newLink(link, destination)
	created.Alias = &alias
	created.ShortUrl = m.shortURL + "/a/" + alias
	writeLink(w, created)
}

// newLink is the answer for a link just stored, without its address.
func newLink(link createdLink, destination string) Link {
	return Link{
		Id:          formatID(link.ID),
		Destination: destination,
		// A new link is not deactivated, and its expiration is in the future.
		Status:    LinkStatusActive,
		CreatedAt: link.CreatedAt.UTC(),
		ExpiresAt: utc(link.ExpiresAt),
	}
}

// validate returns what to store, or the problems of every field at once.
func (m *Module) validate(body createRequest) (string, *time.Time, []problem.FieldError) {
	var fields []problem.FieldError
	refuse := func(field string, code problem.FieldErrorCode) {
		fields = append(fields, problem.FieldError{Field: field, Code: code})
	}

	var destination string
	if body.Destination != nil {
		destination = *body.Destination
	}
	if code := m.rules.check(destination); code != "" {
		refuse("destination", code)
	}
	if body.Alias != nil {
		if code := checkAlias(*body.Alias); code != "" {
			refuse("alias", code)
		}
	}

	var expiresAt *time.Time
	if body.ExpiresAt != nil {
		t, err := time.Parse(time.RFC3339Nano, *body.ExpiresAt)
		// PostgreSQL keeps microseconds: what is returned is what is stored.
		t = t.UTC().Truncate(time.Microsecond)
		switch {
		// A year past 9999, which an offset can reach, cannot be written back.
		case err != nil || t.Year() > 9999:
			refuse("expiresAt", problem.FieldErrorCodeInvalidFormat)
		case !t.After(m.now()):
			refuse("expiresAt", problem.FieldErrorCodeNotInFuture)
		default:
			expiresAt = &t
		}
	}
	return destination, expiresAt, fields
}

// createWithKey stores the link with a random key, drawing another one while
// the key is taken (AC-LNK-03). Any other error ends it.
func (m *Module) createWithKey(ctx context.Context, owner ID, destination string, expiresAt *time.Time) (string, createdLink, error) {
	for range maxKeyAttempts {
		key, err := m.newKey()
		if err != nil {
			return "", createdLink{}, err
		}
		link, err := m.store.createKeyLink(ctx, owner, key, destination, expiresAt)
		if errors.Is(err, errKeyTaken) {
			continue
		}
		return key, link, err
	}
	return "", createdLink{}, fmt.Errorf("%d attempts: %w", maxKeyAttempts, errKeyTaken)
}

// decode reads a JSON object from a body whose Content-Type is
// application/json. On failure it has answered the request.
func decode(w http.ResponseWriter, r *http.Request) (createRequest, bool) {
	var body createRequest
	// A form of another origin cannot send this type without asking first.
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err == nil && mediaType == "application/json" {
		var content []byte
		content, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		// Invalid UTF-8 would be replaced while decoding, and so change the
		// destination without anyone knowing.
		if err == nil && utf8.Valid(content) &&
			bytes.HasPrefix(bytes.TrimLeft(content, " \t\r\n"), []byte("{")) &&
			json.Unmarshal(content, &body) == nil {
			return body, true
		}
	}
	writeProblem(w, http.StatusBadRequest, problem.ProblemCodeInvalidRequest, nil)
	return createRequest{}, false
}

// fail answers a request that could not be served and logs why, without any
// value of the request.
func (m *Module) fail(w http.ResponseWriter, r *http.Request, step string, err error) {
	// The client left, which is no fault of the server.
	if errors.Is(r.Context().Err(), context.Canceled) && errors.Is(err, context.Canceled) {
		w.WriteHeader(statusClientClosedRequest)
		return
	}
	m.logger.ErrorContext(r.Context(), "link creation failed", "step", step, "reason", reason(err))
	writeProblem(w, http.StatusInternalServerError, problem.ProblemCodeInternalError, nil)
}

// reason describes an error without its message, which may quote a value.
func reason(err error) string {
	var pg *pgconn.PgError
	var network net.Error
	switch {
	case errors.Is(err, errKeyTaken):
		return "every drawn key was taken"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "timeout"
	case errors.As(err, &pg):
		return "database error, SQLSTATE " + pg.Code
	default:
		return fmt.Sprintf("error of type %T", err)
	}
}

// formatID writes an ID as a UUID.
func formatID(id ID) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func writeLink(w http.ResponseWriter, link Link) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	// A failed write means the client is gone, and there is no one to tell.
	_ = json.NewEncoder(w).Encode(link)
}

func writeProblem(w http.ResponseWriter, status int, code problem.ProblemCode, fields *[]problem.FieldError) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem.Problem{
		Title:  http.StatusText(status),
		Status: status,
		Code:   code,
		Errors: fields,
	})
}
