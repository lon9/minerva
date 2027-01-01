package poll_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/sdk/go/internal/poll"
)

func TestUntilWrapsTheContextErrorWhenTheContextEndsDuringGet(t *testing.T) {
	// Arrange: get fails with its own error type once the context is done,
	// as a gRPC client does.
	errTransport := errors.New("rpc error: code = DeadlineExceeded")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	get := func(ctx context.Context) (int, error) {
		<-ctx.Done()
		return 0, errTransport
	}

	// Act
	_, err := poll.Until(ctx, time.Millisecond, get, func(int) bool { return false })

	// Assert
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want it to match context.DeadlineExceeded", err)
	}
	if !errors.Is(err, errTransport) {
		t.Errorf("err = %v, want it to keep the original error", err)
	}
}

func TestUntilReturnsTheGetErrorWhenTheContextIsStillLive(t *testing.T) {
	// Arrange
	boom := errors.New("boom")

	// Act
	_, err := poll.Until(context.Background(), time.Millisecond,
		func(context.Context) (int, error) { return 0, boom }, func(int) bool { return false })

	// Assert
	if err != boom {
		t.Errorf("err = %v, want %v unchanged", err, boom)
	}
}

func TestUntilStopsWhenDoneReportsTrue(t *testing.T) {
	// Arrange
	n := 0

	// Act
	v, err := poll.Until(context.Background(), time.Millisecond,
		func(context.Context) (int, error) { n++; return n, nil }, func(v int) bool { return v == 3 })

	// Assert
	if err != nil || v != 3 {
		t.Errorf("Until = %d, %v, want 3, nil", v, err)
	}
}

func TestUntilReportsTheFailingReadWhenTheDeadlinePasses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	reads := 0
	get := func(context.Context) (string, error) {
		reads++
		if reads == 1 {
			return "pending", nil
		}
		return "", status.Error(codes.Unavailable, "backend down")
	}

	v, err := poll.Until(ctx, time.Millisecond, get, func(string) bool { return false })

	if !errors.Is(err, context.DeadlineExceeded) || status.Code(err) != codes.Unavailable {
		t.Fatalf("err = %v, want the deadline and the failing read", err)
	}
	if v != "pending" {
		t.Errorf("value = %q, want the last one read", v)
	}
}
