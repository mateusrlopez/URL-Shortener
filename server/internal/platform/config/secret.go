package config

import (
	"fmt"
	"io"
	"unique"
)

const redacted = "[redacted]"

// Secret holds a value that must not be written anywhere. Printing it with fmt,
// logging it or encoding it, on its own or inside a struct, gives a placeholder
// or an address, never the value.
type Secret struct {
	// A handle and not a string: fmt does not call Format on an unexported
	// field, and prints what is in it. Of a handle that is an address. Equal
	// values have equal handles, so Config stays comparable.
	value unique.Handle[string]
}

// NewSecret wraps value.
func NewSecret(value string) Secret { return Secret{value: unique.Make(value)} }

// Reveal returns the value, to hand it to whatever has to use it.
func (s Secret) Reveal() string {
	if s == (Secret{}) {
		return ""
	}
	return s.value.Value()
}

// Format covers every verb of fmt, %#v and %x included.
func (s Secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redacted) }

// MarshalText covers slog and encoding/json.
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }
