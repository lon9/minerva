package observability_test

import (
	"bytes"
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/observability"
)

func TestStart_stopFlushesEvenAfterTheRunContextIsCancelled(t *testing.T) {
	// Arrange
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	ctx, cancel := context.WithCancel(context.Background())
	stop, err := observability.Start(ctx, logger, observability.Config{ServiceName: "start-test", ServiceVersion: "test"}, time.Second)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Act
	cancel()
	stop()

	// Assert
	if logs.Len() != 0 {
		t.Fatalf("stop logged a flush failure on a cancelled run context: %s", logs.String())
	}
}
