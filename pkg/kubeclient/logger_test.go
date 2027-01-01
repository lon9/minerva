package kubeclient

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"
)

func TestEnsureControllerRuntimeLogger_RoutesToSlogDefault(t *testing.T) {
	// Arrange
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	// Act
	ensureControllerRuntimeLogger()
	ctrllog.Log.WithName("probe").Info("hello from controller-runtime")

	// Assert
	if !strings.Contains(buf.String(), "hello from controller-runtime") {
		t.Fatalf("controller-runtime log did not reach slog.Default: %q", buf.String())
	}
}
