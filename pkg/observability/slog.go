package observability

import (
	"context"
	"io"
	"log/slog"

	"go.opentelemetry.io/otel/trace"
)

// slogHandler adds trace_id/span_id attributes to records handled with a
// context carrying a valid trace.SpanContext, then delegates to next
// unchanged (design doc 11章, trace-log correlation).
type slogHandler struct {
	next slog.Handler
}

// WrapSlogHandler wraps next so records logged with a context that carries
// an active span get trace_id/span_id attributes automatically.
func WrapSlogHandler(next slog.Handler) slog.Handler {
	return &slogHandler{next: next}
}

func (h *slogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *slogHandler) Handle(ctx context.Context, record slog.Record) error {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		record.AddAttrs(
			slog.String("trace_id", sc.TraceID().String()),
			slog.String("span_id", sc.SpanID().String()),
		)
	}
	return h.next.Handle(ctx, record)
}

func (h *slogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &slogHandler{next: h.next.WithAttrs(attrs)}
}

func (h *slogHandler) WithGroup(name string) slog.Handler {
	return &slogHandler{next: h.next.WithGroup(name)}
}

// NewLogger returns the JSON-handler, trace-correlated *slog.Logger every
// cmd/*/main.go is expected to log through, writing to w. It also installs the
// logger as the slog default, so code that logs through slog.Default() (such as
// connecterr.Internal without an explicit logger) carries trace_id too and the
// trace_id handed to a client finds the server log entry.
func NewLogger(w io.Writer) *slog.Logger {
	logger := slog.New(WrapSlogHandler(slog.NewJSONHandler(w, nil)))
	slog.SetDefault(logger)
	return logger
}
