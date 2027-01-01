package llm

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// ErrorKind is the provider-independent class of a failure.
type ErrorKind string

const (
	KindAuth            ErrorKind = "auth"
	KindRateLimit       ErrorKind = "rate_limit"
	KindContextExceeded ErrorKind = "context_exceeded"
	KindUnavailable     ErrorKind = "unavailable"
	KindInvalidRequest  ErrorKind = "invalid_request"
)

// maxErrorMessageBytes bounds the provider text kept in an Error so a large
// error body cannot flood logs or stored status fields.
const maxErrorMessageBytes = 500

// Error is a classified provider failure. Message never contains the API key.
type Error struct {
	Kind    ErrorKind
	Status  int
	Message string
	// Err is the underlying cause, if any (for example ErrBlockedAddress).
	Err error
}

func (e *Error) Unwrap() error { return e.Err }

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("llm: %s (status %d)", e.Kind, e.Status)
	}
	return fmt.Sprintf("llm: %s (status %d): %s", e.Kind, e.Status, e.Message)
}

// Retryable reports whether trying again later may succeed.
func (e *Error) Retryable() bool {
	return e.Kind == KindRateLimit || e.Kind == KindUnavailable
}

// KindOf returns the ErrorKind of err. Errors that are not *Error (network
// failures, timeouts) are treated as transient unavailability; nil gives "".
func KindOf(err error) ErrorKind {
	if err == nil {
		return ""
	}
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Kind
	}
	return KindUnavailable
}

var contextExceededMarkers = []string{
	"context_length_exceeded",
	"maximum context length",
	"prompt is too long",
	"context window",
	"too many tokens",
}

// newStatusError classifies a non-2xx response. apiKey, when non-empty, is
// scrubbed from the retained body text.
func newStatusError(status int, body []byte, apiKey string) *Error {
	text := string(body)
	return &Error{
		Kind:    classifyStatus(status, strings.ToLower(text)),
		Status:  status,
		Message: sanitizeMessage(text, apiKey),
	}
}

func classifyStatus(status int, lowerBody string) ErrorKind {
	switch {
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return KindAuth
	case status == http.StatusTooManyRequests:
		return KindRateLimit
	case status == http.StatusRequestEntityTooLarge:
		return KindContextExceeded
	case status >= 500:
		return KindUnavailable
	}
	for _, m := range contextExceededMarkers {
		if strings.Contains(lowerBody, m) {
			return KindContextExceeded
		}
	}
	return KindInvalidRequest
}

func sanitizeMessage(text, apiKey string) string {
	if apiKey != "" {
		text = strings.ReplaceAll(text, apiKey, "[redacted]")
	}
	text = strings.TrimSpace(text)
	if len(text) > maxErrorMessageBytes {
		text = text[:maxErrorMessageBytes]
	}
	return text
}
