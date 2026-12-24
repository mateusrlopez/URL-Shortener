package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/problem"
)

// maxBodyBytes is well above the largest valid body, with every character of
// an email and a password escaped.
const maxBodyBytes = 16 << 10

// statusClientClosedRequest records a request whose client left before the
// answer. NGINX uses the same number; no standard one exists.
const statusClientClosedRequest = 499

// The limits of api/openapi.yaml, in characters.
const (
	maxEmailLength    = 254
	minPasswordLength = 12
	maxPasswordLength = 128
)

// decode reads a JSON object into dst, from a body whose Content-Type is
// application/json. On failure it has answered the request.
// The generated types are not used: their email type rejects a bad address
// while decoding, which would be a 400 instead of a 422.
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	// A form of another origin cannot send this type without asking first.
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil ||
		mediaType != "application/json" {
		writeInvalidRequest(w)
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	// Invalid UTF-8 would be replaced while decoding, and so change a
	// password without anyone knowing.
	if err != nil || !utf8.Valid(body) ||
		!bytes.HasPrefix(bytes.TrimLeft(body, " \t\r\n"), []byte("{")) ||
		json.Unmarshal(body, dst) != nil {
		writeInvalidRequest(w)
		return false
	}
	return true
}

// checkEmail returns the normalized email: without surrounding spaces and all
// in lowercase. It accepts an address alone, in printable ASCII.
func checkEmail(value *string, fields *[]problem.FieldError) string {
	var email string
	if value != nil {
		email = strings.TrimSpace(*value)
	}
	invalid := func(code problem.FieldErrorCode) string {
		*fields = append(*fields, problem.FieldError{Field: "email", Code: code})
		return ""
	}
	switch {
	case email == "":
		return invalid(problem.FieldErrorCodeRequired)
	case utf8.RuneCountInString(email) > maxEmailLength:
		return invalid(problem.FieldErrorCodeTooLong)
	// Checked before lowercasing, which turns some other characters into
	// ASCII ones.
	case !isBareAddress(email):
		return invalid(problem.FieldErrorCodeInvalidFormat)
	}
	return strings.ToLower(email)
}

// isBareAddress reports whether value is an address without a display name,
// angle brackets, quoting, spaces or control characters, so that it can go into
// the headers of a message.
func isBareAddress(value string) bool {
	for _, c := range value {
		if c <= ' ' || c > '~' {
			return false
		}
	}
	parsed, err := mail.ParseAddress(value)
	return err == nil && parsed.Address == value
}

// checkNewPassword counts characters, not bytes, and asks for nothing else
// (AC-AUT-01). field is the name of the property in the body.
func checkNewPassword(field string, value *string, fields *[]problem.FieldError) string {
	var password string
	if value != nil {
		password = *value
	}
	var code problem.FieldErrorCode
	switch n := utf8.RuneCountInString(password); {
	case password == "":
		code = problem.FieldErrorCodeRequired
	case n < minPasswordLength:
		code = problem.FieldErrorCodeTooShort
	case n > maxPasswordLength:
		code = problem.FieldErrorCodeTooLong
	default:
		return password
	}
	*fields = append(*fields, problem.FieldError{Field: field, Code: code})
	return ""
}

// fail answers a request that could not be served and logs why, without any
// value of the request.
func (m *Module) fail(w http.ResponseWriter, r *http.Request, operation, step string, err error) {
	// The client left, which is no fault of the server. No one reads the
	// answer: the status is for the request log and the metrics.
	if errors.Is(r.Context().Err(), context.Canceled) {
		// What goes on without the client, such as a revocation, can still
		// fail for a reason of the server.
		if !errors.Is(err, context.Canceled) {
			m.logger.ErrorContext(r.Context(), operation+" failed", "step", step, "reason", reason(err))
		}
		w.WriteHeader(statusClientClosedRequest)
		return
	}
	status := http.StatusInternalServerError
	if errors.Is(err, errBusy) {
		status = http.StatusServiceUnavailable
	}
	m.logger.ErrorContext(r.Context(), operation+" failed", "step", step, "reason", reason(err))
	writeProblem(w, status, problem.ProblemCodeInternalError, nil)
}

// writeAccountBody answers GET /account. The generated type is not used: its
// email type would refuse to encode an address that sign-up accepted.
func writeAccountBody(w http.ResponseWriter, email string, verified bool) {
	w.Header().Set("Content-Type", "application/json")
	// A failed write means the client is gone, and there is no one to tell.
	_ = json.NewEncoder(w).Encode(struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"emailVerified"`
	}{email, verified})
}

func writeInvalidRequest(w http.ResponseWriter) {
	writeProblem(w, http.StatusBadRequest, problem.ProblemCodeInvalidRequest, nil)
}

func writeValidationFailed(w http.ResponseWriter, fields []problem.FieldError) {
	writeProblem(w, http.StatusUnprocessableEntity, problem.ProblemCodeValidationFailed, &fields)
}

func writeProblem(w http.ResponseWriter, status int, code problem.ProblemCode, fields *[]problem.FieldError) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	// A failed write means the client is gone, and there is no one to tell.
	_ = json.NewEncoder(w).Encode(problem.Problem{
		Title:  http.StatusText(status),
		Status: status,
		Code:   code,
		Errors: fields,
	})
}
