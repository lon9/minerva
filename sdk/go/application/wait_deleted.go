package application

import (
	"context"
	"time"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
)

// WaitVolumeDeleted waits until the Volume is gone, and fails when its deletion is blocked.
func (c *Client) WaitVolumeDeleted(ctx context.Context, projectID, environmentID, volumeID string, interval time.Duration) error {
	return poll.Gone(ctx, interval, func(ctx context.Context) (*commonv1.ResourceStatus, error) {
		r, err := c.GetVolume(ctx, projectID, environmentID, volumeID)
		return r.GetStatus(), err
	})
}
