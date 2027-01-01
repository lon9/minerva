package storage

import (
	"context"
	"time"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// WaitBucket polls GetBucket until the Bucket is settled or blocked.
func (c *Client) WaitBucket(ctx context.Context, projectID, name string, interval time.Duration) (*storagev1.Bucket, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*storagev1.Bucket, error) {
			return c.GetBucket(ctx, projectID, name)
		},
		func(r *storagev1.Bucket) bool {
			s := r.GetStatus()
			return status.Settled(s) || status.Blocked(s)
		})
}
