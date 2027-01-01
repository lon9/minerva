package secret

import (
	"fmt"
	"io"
	"log/slog"
)

// redacted is what a Value renders as everywhere.
const redacted = "[REDACTED]"

// Value holds a plaintext secret value inside this process. Every way of
// printing, logging or marshalling it yields "[REDACTED]", so passing one to a
// logger or an error by mistake leaks nothing. Bytes is the only way out.
type Value struct {
	// A function rather than the bytes: fmt cannot call Format on a Value held
	// in an unexported field, and would otherwise print what it holds, following
	// a pointer too.
	get func() []byte
}

// NewValue wraps b without copying it.
func NewValue(b []byte) Value { return Value{get: func() []byte { return b }} }

// Bytes returns the plaintext.
func (v Value) Bytes() []byte {
	if v.get == nil {
		return nil
	}
	return v.get()
}

// Format covers every fmt verb, %x and %#v included.
func (Value) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, redacted) }

// String implements fmt.Stringer.
func (Value) String() string { return redacted }

// LogValue implements slog.LogValuer.
func (Value) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON keeps the value out of JSON encodings of containing structs.
func (Value) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }
