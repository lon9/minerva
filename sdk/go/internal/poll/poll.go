// Package poll repeats a Get call until the resource reaches a state the
// caller treats as final.
package poll

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// DefaultInterval is how often Until asks again when interval is not positive.
const DefaultInterval = 2 * time.Second

// Until calls get, then again every interval, until done reports true for the
// returned value, get fails for a reason that will not pass, or ctx ends. A
// get that fails with Unavailable or DeadlineExceeded is read again for as long
// as ctx lasts, so a ctx without a deadline waits out an outage of any length.
// It returns the last value read. When ctx ends while reads are failing, or
// while get is running, the error wraps ctx's error as well as get's (a gRPC
// client reports the cancelled call as its own status error, which errors.Is
// does not match against context.DeadlineExceeded).
func Until[T any](ctx context.Context, interval time.Duration, get func(context.Context) (T, error), done func(T) bool) (T, error) {
	if interval <= 0 {
		interval = DefaultInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var last T
	// failed is the latest read's error while reads fail for a reason that may pass.
	var failed error
	for {
		v, err := get(ctx)
		switch {
		case err == nil:
			if done(v) {
				return v, nil
			}
			last, failed = v, nil
		case endedContextError(ctx) != nil:
			// The read that ctx cut off says less than the one that failed by itself.
			return last, fmt.Errorf("%w: %w", endedContextError(ctx), cmp.Or(failed, err))
		case !transient(err):
			return v, err
		default:
			failed = err
		}
		select {
		case <-ctx.Done():
			if failed != nil {
				return last, fmt.Errorf("%w: %w", ctx.Err(), failed)
			}
			return last, ctx.Err()
		case <-ticker.C:
		}
	}
}

// transient reports whether reading again can get past err. A rate limit is
// not one: waiting on would spend more of it.
func transient(err error) bool {
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded:
		return true
	}
	return false
}

// endedContextError is ctx's error once ctx has ended, nil before. A gRPC
// client enforces the deadline with its own timer, which can fire before
// ctx.Err() reports it, so a passed deadline counts as ended too.
func endedContextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}
