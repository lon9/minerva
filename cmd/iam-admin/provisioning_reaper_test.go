package main

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

type countingReaper struct{ calls atomic.Int32 }

func (c *countingReaper) ReapStaleProvisioning(context.Context, time.Time, time.Duration) (int, error) {
	c.calls.Add(1)
	return 0, nil
}

func TestRunProvisioningReaper_sweepsOnEveryTickAndStopsWithTheContext(t *testing.T) {
	// Arrange
	reaper := &countingReaper{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	// Act
	go func() {
		runProvisioningReaper(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), reaper, 5*time.Millisecond)
		close(done)
	}()
	deadline := time.After(2 * time.Second)
	for reaper.calls.Load() < 2 {
		select {
		case <-deadline:
			t.Fatalf("reaper swept %d times, want at least 2", reaper.calls.Load())
		case <-time.After(time.Millisecond):
		}
	}
	cancel()

	// Assert
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("reaper did not stop after the context was cancelled")
	}
}
