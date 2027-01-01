package llm

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestKindOf_ClassifiesHTTPStatus(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   ErrorKind
	}{
		{"unauthorized is auth", http.StatusUnauthorized, "", KindAuth},
		{"forbidden is auth", http.StatusForbidden, "", KindAuth},
		{"429 is rate limit", http.StatusTooManyRequests, "", KindRateLimit},
		{"500 is unavailable", http.StatusInternalServerError, "", KindUnavailable},
		{"503 is unavailable", http.StatusServiceUnavailable, "", KindUnavailable},
		{"529 overloaded is unavailable", 529, "", KindUnavailable},
		{"400 is invalid request", http.StatusBadRequest, "bad field", KindInvalidRequest},
		{"404 is invalid request", http.StatusNotFound, "", KindInvalidRequest},
		{"400 context_length_exceeded is context exceeded", http.StatusBadRequest, `{"error":{"code":"context_length_exceeded"}}`, KindContextExceeded},
		{"400 maximum context length is context exceeded", http.StatusBadRequest, "This model's maximum context length is 8192 tokens", KindContextExceeded},
		{"400 prompt is too long is context exceeded", http.StatusBadRequest, "prompt is too long: 250000 tokens > 200000 maximum", KindContextExceeded},
		{"413 is context exceeded", http.StatusRequestEntityTooLarge, "", KindContextExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := newStatusError(tt.status, []byte(tt.body), "")
			if got := KindOf(err); got != tt.want {
				t.Fatalf("KindOf = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestKindOf_WrappedAndForeignErrors(t *testing.T) {
	wrapped := fmt.Errorf("step failed: %w", &Error{Kind: KindRateLimit})
	if got := KindOf(wrapped); got != KindRateLimit {
		t.Fatalf("wrapped KindOf = %v, want rate limit", got)
	}
	if got := KindOf(errors.New("boom")); got != KindUnavailable {
		t.Fatalf("foreign error KindOf = %v, want unavailable", got)
	}
	if got := KindOf(nil); got != "" {
		t.Fatalf("nil KindOf = %q, want empty", got)
	}
}

func TestStatusError_RedactsAPIKeyAndTruncates(t *testing.T) {
	const key = "sk-super-secret-key"
	body := `{"error":"invalid key ` + key + `"}` + strings.Repeat("x", 2000)

	err := newStatusError(http.StatusUnauthorized, []byte(body), key)

	msg := err.Error()
	if strings.Contains(msg, key) {
		t.Fatalf("error leaks the api key: %s", msg)
	}
	if !strings.Contains(msg, "[redacted]") {
		t.Fatalf("error should mark the redaction: %s", msg)
	}
	if len(msg) > maxErrorMessageBytes+64 {
		t.Fatalf("error not truncated: %d bytes", len(msg))
	}
}

func TestRetryable(t *testing.T) {
	for kind, want := range map[ErrorKind]bool{
		KindRateLimit: true, KindUnavailable: true,
		KindAuth: false, KindInvalidRequest: false, KindContextExceeded: false,
	} {
		if got := (&Error{Kind: kind}).Retryable(); got != want {
			t.Errorf("%s Retryable = %v, want %v", kind, got, want)
		}
	}
}
