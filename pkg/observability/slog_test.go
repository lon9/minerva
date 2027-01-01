package observability_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/lon9/minerva/pkg/observability"
)

// recordingHandler captures the last slog.Record it was asked to handle, so
// tests can inspect exactly what WrapSlogHandler passed through.
type recordingHandler struct {
	last slog.Record
}

func (h *recordingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordingHandler) Handle(_ context.Context, record slog.Record) error {
	h.last = record
	return nil
}

func (h *recordingHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(_ string) slog.Handler      { return h }

func attrValue(t *testing.T, record slog.Record, key string) (string, bool) {
	t.Helper()
	var value string
	var found bool
	record.Attrs(func(a slog.Attr) bool {
		if a.Key == key {
			value = a.Value.String()
			found = true
			return false
		}
		return true
	})
	return value, found
}

func TestWrapSlogHandler_addsTraceAndSpanIDWhenContextHasSpan(t *testing.T) {
	// Arrange
	inner := &recordingHandler{}
	handler := observability.WrapSlogHandler(inner)
	logger := slog.New(handler)

	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(tracetest.NewInMemoryExporter()))
	defer func() { _ = tp.Shutdown(context.Background()) }()
	ctx, span := tp.Tracer("slog_test").Start(context.Background(), "op")
	defer span.End()

	// Act
	logger.InfoContext(ctx, "hello")

	// Assert
	traceID, ok := attrValue(t, inner.last, "trace_id")
	if !ok || traceID == "" {
		t.Fatalf("expected non-empty trace_id attribute, got %q (present=%v)", traceID, ok)
	}
	spanID, ok := attrValue(t, inner.last, "span_id")
	if !ok || spanID == "" {
		t.Fatalf("expected non-empty span_id attribute, got %q (present=%v)", spanID, ok)
	}
}

func TestWrapSlogHandler_leavesRecordUnchangedWithoutSpanInContext(t *testing.T) {
	// Arrange
	inner := &recordingHandler{}
	handler := observability.WrapSlogHandler(inner)
	logger := slog.New(handler)

	// Act
	logger.InfoContext(context.Background(), "hello")

	// Assert
	if _, ok := attrValue(t, inner.last, "trace_id"); ok {
		t.Fatal("expected no trace_id attribute without a span in context")
	}
	if _, ok := attrValue(t, inner.last, "span_id"); ok {
		t.Fatal("expected no span_id attribute without a span in context")
	}
}

func TestWrapSlogHandler_WithAttrsAndWithGroup_stillCorrelateTrace(t *testing.T) {
	// Arrange: With* must return a handler that keeps wrapping next, not
	// unwrap back to the caller's raw handler.
	inner := &recordingHandler{}
	handler := observability.WrapSlogHandler(inner).
		WithAttrs([]slog.Attr{slog.String("component", "test")}).
		WithGroup("req")
	logger := slog.New(handler)

	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(tracetest.NewInMemoryExporter()))
	defer func() { _ = tp.Shutdown(context.Background()) }()
	ctx, span := tp.Tracer("slog_test").Start(context.Background(), "op")
	defer span.End()

	// Act
	logger.InfoContext(ctx, "hello")

	// Assert
	if _, ok := attrValue(t, inner.last, "trace_id"); !ok {
		t.Fatal("expected trace_id attribute to survive WithAttrs/WithGroup chaining")
	}
}

func TestNewLogger_writesJSONWithTraceCorrelation(t *testing.T) {
	// Arrange: every cmd/*/main.go hand-rolled this exact
	// slog.New(WrapSlogHandler(slog.NewJSONHandler(w, nil))) construction;
	// NewLogger replaces all of them.
	var buf bytes.Buffer
	logger := observability.NewLogger(&buf)

	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(tracetest.NewInMemoryExporter()))
	defer func() { _ = tp.Shutdown(context.Background()) }()
	ctx, span := tp.Tracer("slog_test").Start(context.Background(), "op")

	// Act
	logger.InfoContext(ctx, "hello", "k", "v")
	span.End()

	// Assert
	var decoded map[string]any
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("expected valid JSON output, got %q: %v", buf.String(), err)
	}
	if decoded["msg"] != "hello" {
		t.Fatalf("msg = %v, want %q", decoded["msg"], "hello")
	}
	if decoded["k"] != "v" {
		t.Fatalf("k = %v, want %q", decoded["k"], "v")
	}
	if _, ok := decoded["trace_id"]; !ok {
		t.Fatal("expected trace_id field from trace-log correlation, got none")
	}
}

func TestNewLogger_becomesTheDefaultLoggerSoUnwiredCallersCorrelateTraces(t *testing.T) {
	// Arrange: pkg/connecterr.Internal falls back to slog.Default() when a
	// service passes no logger, and the trace_id it returns to the client
	// must then be findable in the server log.
	previous := slog.Default()
	defer slog.SetDefault(previous)
	var buf bytes.Buffer
	observability.NewLogger(&buf)

	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(tracetest.NewInMemoryExporter()))
	defer func() { _ = tp.Shutdown(context.Background()) }()
	ctx, span := tp.Tracer("slog_test").Start(context.Background(), "op")

	// Act
	slog.ErrorContext(ctx, "unexpected error")
	span.End()

	// Assert
	var decoded map[string]any
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("expected the default logger to write JSON, got %q: %v", buf.String(), err)
	}
	if _, ok := decoded["trace_id"]; !ok {
		t.Fatal("expected trace_id on a record logged through slog.Default()")
	}
}
