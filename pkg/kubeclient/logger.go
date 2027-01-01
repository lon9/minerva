package kubeclient

import (
	"context"
	"log/slog"
	"sync"

	"github.com/go-logr/logr"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"
)

var loggerOnce sync.Once

// ensureControllerRuntimeLogger points controller-runtime's logger at
// slog.Default, once. controller-runtime prints a stack trace ("log.SetLogger
// was never called") the first time a client is built without one, which
// happens in a running service when a cluster is added by a Registry refresh.
func ensureControllerRuntimeLogger() {
	loggerOnce.Do(func() {
		ctrllog.SetLogger(logr.FromSlogHandler(defaultSlogHandler{}))
	})
}

// defaultSlogHandler resolves slog.Default at each call, so a service that
// replaces the default logger after startup is still followed. WithAttrs and
// WithGroup are recorded and replayed on the current default, never derived
// once and kept.
type defaultSlogHandler struct {
	steps []func(slog.Handler) slog.Handler
}

func (h defaultSlogHandler) current() slog.Handler {
	out := slog.Default().Handler()
	for _, step := range h.steps {
		out = step(out)
	}
	return out
}

func (h defaultSlogHandler) with(step func(slog.Handler) slog.Handler) slog.Handler {
	steps := make([]func(slog.Handler) slog.Handler, 0, len(h.steps)+1)
	steps = append(steps, h.steps...)
	return defaultSlogHandler{steps: append(steps, step)}
}

func (h defaultSlogHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.current().Enabled(ctx, l)
}

func (h defaultSlogHandler) Handle(ctx context.Context, r slog.Record) error {
	return h.current().Handle(ctx, r)
}

func (h defaultSlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return h.with(func(base slog.Handler) slog.Handler { return base.WithAttrs(attrs) })
}

func (h defaultSlogHandler) WithGroup(name string) slog.Handler {
	return h.with(func(base slog.Handler) slog.Handler { return base.WithGroup(name) })
}
