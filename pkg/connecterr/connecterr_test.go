package connecterr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestInternalHidesDetailFromClientAndLogsIt(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	secret := errors.New("pq: password authentication failed for user \"minerva\"")

	err := Internal(context.Background(), logger, "project", secret)

	if code := connect.CodeOf(err); code != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", code)
	}
	if strings.Contains(err.Error(), "password") {
		t.Fatalf("client-facing error leaks detail: %v", err)
	}
	if !strings.Contains(err.Error(), "project: internal error") {
		t.Fatalf("err = %v, want it to name the service", err)
	}
	logged := buf.String()
	if !strings.Contains(logged, "project: unexpected error") || !strings.Contains(logged, "password authentication failed") {
		t.Fatalf("log = %q, want the service prefix and the underlying error", logged)
	}
}

func TestInternalNilLoggerStillReturnsGenericError(t *testing.T) {
	err := Internal(context.Background(), nil, "x", errors.New("boom"))
	if connect.CodeOf(err) != connect.CodeInternal || strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestInternalMapsCancelledRequestToCanceledWithoutErrorLog(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	wrapped := fmt.Errorf("get environment: %w", status.Error(codes.Canceled, "context canceled"))

	err := Internal(ctx, logger, "build", wrapped)

	if code := connect.CodeOf(err); code != connect.CodeCanceled {
		t.Fatalf("code = %v, want Canceled", code)
	}
	if strings.Contains(buf.String(), "ERROR") {
		t.Fatalf("log = %q, a cancelled request must not be logged as an error", buf.String())
	}
}

func TestInternalKeepsInternalWhenContextIsLive(t *testing.T) {
	err := Internal(context.Background(), nil, "x", status.Error(codes.Canceled, "upstream gave up"))
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
}

func TestInternalMapsUnreachableBackendToUnavailable(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"connection refused", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}},
		{"wrapped dial error", fmt.Errorf("list applications: %w", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no route to host")})},
		{"client timeout", fmt.Errorf("get: %w", &net.DNSError{IsTimeout: true})},
		{"api server deadline", fmt.Errorf("list: %w", context.DeadlineExceeded)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, nil))

			err := Internal(context.Background(), logger, "application", tt.err)

			if code := connect.CodeOf(err); code != connect.CodeUnavailable {
				t.Fatalf("code = %v, want Unavailable", code)
			}
			if !strings.Contains(err.Error(), "application: backend unavailable") {
				t.Fatalf("err = %v, want it to name the service", err)
			}
			if !strings.Contains(buf.String(), "application: unexpected error") {
				t.Fatalf("log = %q, the cause must still be logged", buf.String())
			}
		})
	}
}

func spanContext(t *testing.T) (context.Context, string) {
	t.Helper()
	traceID, err := trace.TraceIDFromHex("0102030405060708090a0b0c0d0e0f10")
	if err != nil {
		t.Fatal(err)
	}
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
		TraceFlags: trace.FlagsSampled,
	})
	return trace.ContextWithSpanContext(context.Background(), sc), traceID.String()
}

func TestInternalCarriesTraceIDInMessageAndDetail(t *testing.T) {
	ctx, traceID := spanContext(t)

	err := Internal(ctx, nil, "project", errors.New("boom"))

	if !strings.Contains(err.Error(), "project: internal error (trace_id="+traceID+")") {
		t.Fatalf("err = %v, want the trace id in the message", err)
	}
	if got := TraceIDOf(err); got != traceID {
		t.Fatalf("TraceIDOf = %q, want %q", got, traceID)
	}
	if got := ReasonOf(err); got != ReasonInternal {
		t.Fatalf("ReasonOf = %q, want %q", got, ReasonInternal)
	}
}

func TestInternalWithoutSpanOmitsTraceID(t *testing.T) {
	err := Internal(context.Background(), nil, "project", errors.New("boom"))

	if strings.Contains(err.Error(), "trace_id") {
		t.Fatalf("err = %v, want no trace id without a span", err)
	}
	if TraceIDOf(err) != "" {
		t.Fatalf("TraceIDOf = %q, want empty", TraceIDOf(err))
	}
}

func TestInternalUnavailableAlsoCarriesTraceID(t *testing.T) {
	ctx, traceID := spanContext(t)

	err := Internal(ctx, nil, "build", fmt.Errorf("get: %w", context.DeadlineExceeded))

	if connect.CodeOf(err) != connect.CodeUnavailable || TraceIDOf(err) != traceID {
		t.Fatalf("err = %v, trace = %q", err, TraceIDOf(err))
	}
	if ReasonOf(err) != ReasonUnavailable {
		t.Fatalf("ReasonOf = %q, want %q", ReasonOf(err), ReasonUnavailable)
	}
}

func TestWithReasonAddsMachineReadableReason(t *testing.T) {
	base := connect.NewError(connect.CodeResourceExhausted, "application quota exceeded")

	err := WithReason(base, ReasonQuotaExceeded)

	if connect.CodeOf(err) != connect.CodeResourceExhausted || err.Error() != base.Error() {
		t.Fatalf("code/message changed: %v", err)
	}
	if got := ReasonOf(err); got != ReasonQuotaExceeded {
		t.Fatalf("ReasonOf = %q", got)
	}
}

func TestReasonOfPlainErrorIsEmpty(t *testing.T) {
	if ReasonOf(errors.New("x")) != "" || ReasonOf(nil) != "" {
		t.Fatal("want empty reason")
	}
	if ReasonOf(connect.NewError(connect.CodeNotFound, "x")) != "" {
		t.Fatal("want empty reason for an error without details")
	}
}

func TestUnavailableCarriesTraceIDAndReasonWithoutBackendDetail(t *testing.T) {
	ctx, traceID := spanContext(t)

	err := Unavailable(ctx, nil, "registry", errors.New("dial tcp 10.0.0.9:5000: refused"))

	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("code = %v, want Unavailable", connect.CodeOf(err))
	}
	if !strings.Contains(err.Error(), "registry: backend unavailable (trace_id="+traceID+")") || strings.Contains(err.Error(), "10.0.0.9") {
		t.Fatalf("err = %v, want the trace id and no backend detail", err)
	}
	if TraceIDOf(err) != traceID || ReasonOf(err) != ReasonUnavailable {
		t.Fatalf("trace = %q, reason = %q", TraceIDOf(err), ReasonOf(err))
	}
}

// pastDeadline is a context whose deadline has passed although Err does not say
// so yet, as when a client enforces the same deadline with an earlier timer.
type pastDeadline struct{ context.Context }

func (pastDeadline) Deadline() (time.Time, bool) { return time.Now().Add(-time.Millisecond), true }

func TestInternalReportsAPassedDeadlineAsDeadlineExceeded(t *testing.T) {
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	tests := []struct {
		name string
		ctx  context.Context
	}{
		{"context ended by its deadline", expired},
		{"deadline passed before the context noticed", pastDeadline{context.Background()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, nil))

			err := Internal(tt.ctx, logger, "workspace", errors.New("boom"))

			if code := connect.CodeOf(err); code != connect.CodeDeadlineExceeded {
				t.Fatalf("code = %v, want DeadlineExceeded", code)
			}
			if strings.Contains(err.Error(), "cancel") {
				t.Fatalf("err = %v, an agent reads \"cancelled\" as a refusal", err)
			}
			if strings.Contains(buf.String(), "ERROR") {
				t.Fatalf("log = %q, a passed deadline must not be logged as an error", buf.String())
			}
		})
	}
}
