package cmdutil

import (
	"context"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	staleAttempts = 5
	staleBackoff  = 200 * time.Millisecond
)

// RetryOnStale runs update, which must read the resource, put its etag on the
// request and send it, and runs it again while the server answers ABORTED. An
// update command changes only what its flags name, so reading again and applying
// the same flags is what the user would do by hand. A resource whose status the
// platform is still writing can change between the read and the update.
func RetryOnStale(ctx context.Context, update func() error) error {
	for attempt := 1; ; attempt++ {
		err := update()
		if status.Code(err) != codes.Aborted || attempt == staleAttempts {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(attempt) * staleBackoff):
		}
	}
}
