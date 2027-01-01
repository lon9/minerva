// Package follow reopens a log stream the server ended on purpose. A server ends a follow with the
// access token that opened it (ADR-0139) and at its maximum duration, both with DEADLINE_EXCEEDED.
package follow

import (
	"context"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	retryDelay = time.Second
	// A stream that ends sooner than shortStream with nothing received made no
	// progress; maxStalls of them in a row are a failure, not a cut.
	shortStream = 5 * time.Second
	maxStalls   = 3
)

// Run calls open until the stream ends for any reason other than a cut. open
// reads one stream to its end and reports whether it received anything new;
// it resumes from where the previous one stopped.
func Run(ctx context.Context, open func() (received bool, err error)) error {
	stalls := 0
	for {
		started := time.Now()
		received, err := open()
		if !cut(ctx, err) {
			return err
		}
		if received || time.Since(started) >= shortStream {
			stalls = 0
		} else if stalls++; stalls >= maxStalls {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(retryDelay):
		}
	}
}

// cut reports whether the server ended the stream, as opposed to the caller's
// own context running out.
func cut(ctx context.Context, err error) bool {
	if status.Code(err) != codes.DeadlineExceeded || ctx.Err() != nil {
		return false
	}
	deadline, ok := ctx.Deadline()
	return !ok || time.Now().Before(deadline)
}
