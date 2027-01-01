package application

import (
	"context"
	"time"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// WaitVolume polls GetVolume until the Volume is settled or blocked, or waits
// for the first Application or Job to use it (WaitingForFirstConsumer).
func (c *Client) WaitVolume(ctx context.Context, projectID, environmentID, volumeID string, interval time.Duration) (*applicationv1.Volume, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*applicationv1.Volume, error) {
			return c.GetVolume(ctx, projectID, environmentID, volumeID)
		},
		func(r *applicationv1.Volume) bool {
			s := r.GetStatus()
			return status.Settled(s) || status.Blocked(s) || s.GetReason() == "WaitingForFirstConsumer"
		})
}
