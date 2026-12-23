package config

import (
	"fmt"
	"io"
)

const redacted = "[redacted]"

// Secret holds a value that must not be written anywhere. Printing it with fmt,
// logging it or encoding it, on its own or inside a Config, gives a placeholder.
type Secret struct{ value string }

// NewSecret wraps value.
func NewSecret(value string) Secret { return Secret{value: value} }

// Reveal returns the value, to hand it to whatever has to use it.
func (s Secret) Reveal() string { return s.value }

// Format covers every verb of fmt, %#v and %x included.
func (s Secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redacted) }

// MarshalText covers slog and encoding/json.
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }
