package project

import (
	"context"
	"time"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// environmentParkedReasons leave an Environment in progress until the user
// enables a service or creates its first workload.
var environmentParkedReasons = map[string]bool{"AwaitingProvisioning": true, "NoWorkloadServiceEnabled": true}

// WaitEnvironment polls GetEnvironment until the Environment is settled or
// blocked, or waits for the user's next step (no workload yet).
func (c *Client) WaitEnvironment(ctx context.Context, projectID, environmentID string, interval time.Duration) (*projectv1.Environment, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*projectv1.Environment, error) {
			return c.GetEnvironment(ctx, projectID, environmentID)
		},
		func(r *projectv1.Environment) bool {
			s := r.GetStatus()
			return status.Settled(s) || status.Blocked(s) || environmentParkedReasons[s.GetReason()]
		})
}
