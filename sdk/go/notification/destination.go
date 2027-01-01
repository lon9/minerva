package notification

import (
	"context"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// Project-scoped external destinations (Slack / Discord, ADR-0135). The webhook
// URL is write-only: it goes in on Create/Update and never comes back.

// CreateDestination registers a Slack or Discord destination for a Project.
func (c *Client) CreateDestination(ctx context.Context, req *notificationv1.CreateDestinationRequest) (*notificationv1.Destination, error) {
	resp, err := c.svc.CreateDestination(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.Destination, nil
}

// ListDestinations returns every destination of a Project (the set is small and
// the RPC is not paged).
func (c *Client) ListDestinations(ctx context.Context, projectID string) ([]*notificationv1.Destination, error) {
	resp, err := c.svc.ListDestinations(ctx, &notificationv1.ListDestinationsRequest{ProjectId: projectID})
	if err != nil {
		return nil, err
	}
	return resp.Destinations, nil
}

// GetDestination returns one destination.
func (c *Client) GetDestination(ctx context.Context, projectID, destinationID string) (*notificationv1.Destination, error) {
	resp, err := c.svc.GetDestination(ctx, &notificationv1.GetDestinationRequest{ProjectId: projectID, DestinationId: destinationID})
	if err != nil {
		return nil, err
	}
	return resp.Destination, nil
}

// UpdateDestination changes the fields req.UpdateMask names (name, webhook_url,
// event_type_prefixes, min_severity, enabled), taking their new values from
// req.Resource; the fields it leaves out stay as they are.
func (c *Client) UpdateDestination(ctx context.Context, req *notificationv1.UpdateDestinationRequest) (*notificationv1.Destination, error) {
	resp, err := c.svc.UpdateDestination(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.Destination, nil
}

// DeleteDestination removes a destination.
func (c *Client) DeleteDestination(ctx context.Context, projectID, destinationID string) error {
	_, err := c.svc.DeleteDestination(ctx, &notificationv1.DeleteDestinationRequest{ProjectId: projectID, DestinationId: destinationID})
	return err
}

// TestDestination sends one test message and reports what the destination answered.
func (c *Client) TestDestination(ctx context.Context, projectID, destinationID string) (*notificationv1.TestDestinationResponse, error) {
	return c.svc.TestDestination(ctx, &notificationv1.TestDestinationRequest{ProjectId: projectID, DestinationId: destinationID})
}
