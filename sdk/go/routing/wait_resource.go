package routing

import (
	"context"
	"time"

	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// WaitCustomDomain polls GetCustomDomain until the domain is settled. It stays
// in progress (PendingDNS) until the owner publishes the DNS records.
func (c *Client) WaitCustomDomain(ctx context.Context, projectID, domainID string, interval time.Duration) (*routingv1.CustomDomain, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*routingv1.CustomDomain, error) {
			return c.GetCustomDomain(ctx, projectID, domainID)
		},
		func(r *routingv1.CustomDomain) bool {
			s := r.GetStatus()
			return status.Settled(s) || status.Blocked(s)
		})
}
