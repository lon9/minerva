package kv

import (
	"context"
	"time"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
)

// WaitKVStoreDeleted waits until the KVStore is gone, and fails when its deletion is blocked.
func (c *Client) WaitKVStoreDeleted(ctx context.Context, projectID, environmentID, kvID string, interval time.Duration) error {
	return poll.Gone(ctx, interval, func(ctx context.Context) (*commonv1.ResourceStatus, error) {
		r, err := c.GetKVStore(ctx, projectID, environmentID, kvID)
		return ResourceStatus(r), err
	})
}
