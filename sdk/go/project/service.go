package project

import (
	"context"
	"fmt"
	"time"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// EnableService enables serviceName for projectID (ADR-0030). The server also
// enables any missing OPT_IN hard dependencies.
func (c *Client) EnableService(ctx context.Context, projectID, serviceName string) (*projectv1.EnabledService, error) {
	resp, err := c.svc.EnableService(ctx, &projectv1.EnableServiceRequest{ProjectId: projectID, ServiceName: serviceName})
	if err != nil {
		return nil, err
	}
	return resp.EnabledService, nil
}

// WaitServiceActive polls every interval (a default when not positive) until
// authorization has applied serviceName's enablement, and returns it. Calls to
// the service may be refused before that, and calling it to find out keeps the
// refusal cached for a few seconds. It stops with ctx's error if ctx ends first.
func (c *Client) WaitServiceActive(ctx context.Context, projectID, serviceName string, interval time.Duration) (*projectv1.EnabledService, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*projectv1.EnabledService, error) {
			services, err := c.ListEnabledServices(ctx, projectID)
			if err != nil {
				return nil, err
			}
			for _, s := range services {
				if s.GetServiceName() == serviceName {
					return s, nil
				}
			}
			return nil, fmt.Errorf("minerva: service %q is not enabled on project %s", serviceName, projectID)
		},
		func(s *projectv1.EnabledService) bool {
			return status.Available(s.GetStatus())
		})
}

// DisableService removes serviceName's enablement from projectID. RoleBindings
// the service was granted are left in place.
func (c *Client) DisableService(ctx context.Context, projectID, serviceName string) error {
	_, err := c.svc.DisableService(ctx, &projectv1.DisableServiceRequest{ProjectId: projectID, ServiceName: serviceName})
	return err
}

// ListEnabledServices returns the services currently enabled for projectID.
// The registry is small, so the RPC is not paginated.
func (c *Client) ListEnabledServices(ctx context.Context, projectID string) ([]*projectv1.EnabledService, error) {
	resp, err := c.svc.ListEnabledServices(ctx, &projectv1.ListEnabledServicesRequest{ProjectId: projectID})
	if err != nil {
		return nil, err
	}
	return resp.EnabledServices, nil
}

// ListAvailableServices returns the services projectID can enable with
// EnableService, with their descriptions and dependencies. The registry is
// small, so the RPC is not paginated.
func (c *Client) ListAvailableServices(ctx context.Context, projectID string) ([]*projectv1.AvailableService, error) {
	resp, err := c.svc.ListAvailableServices(ctx, &projectv1.ListAvailableServicesRequest{ProjectId: projectID})
	if err != nil {
		return nil, err
	}
	return resp.Services, nil
}
