package metering

import (
	"context"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

// UsageQuery holds GetProjectUsage's inputs. Zero values mean "let the server
// choose", matching GetProjectUsageRequest's own semantics; the server also
// enforces the per-granularity range limits.
type UsageQuery struct {
	ProjectID string
	// Start and End bound the period [Start, End); the server rounds them to
	// Granularity's UTC boundaries.
	Start, End  time.Time
	Granularity meteringv1.Granularity
	// Meters narrows to these meters; empty means all.
	Meters []string
	// GroupBy splits each meter by the service that produced it when SERVICE.
	GroupBy meteringv1.GroupBy
	// Services narrows to these services; empty means all.
	Services []string
}

// GetProjectUsage returns the Project's metered usage as time series in base
// units. Quantities are decimal strings and points with Complete=false are
// missing data for part of their period.
func (c *Client) GetProjectUsage(ctx context.Context, q UsageQuery) (*meteringv1.GetProjectUsageResponse, error) {
	return c.svc.GetProjectUsage(ctx, &meteringv1.GetProjectUsageRequest{
		ProjectId:   q.ProjectID,
		StartTime:   timestamppb.New(q.Start),
		EndTime:     timestamppb.New(q.End),
		Granularity: q.Granularity,
		Meters:      q.Meters,
		GroupBy:     q.GroupBy,
		Services:    q.Services,
	})
}

// GetOrganizationProjectUsage returns a Project's usage to an owner of organizationID. Unlike
// GetProjectUsage it still works after the Project has been deleted, and returns only the rows
// recorded under that Organization.
func (c *Client) GetOrganizationProjectUsage(ctx context.Context, organizationID string, q UsageQuery) (*meteringv1.GetProjectUsageResponse, error) {
	return c.svc.GetOrganizationProjectUsage(ctx, &meteringv1.GetOrganizationProjectUsageRequest{
		OrganizationId: organizationID,
		ProjectId:      q.ProjectID,
		StartTime:      timestamppb.New(q.Start),
		EndTime:        timestamppb.New(q.End),
		Granularity:    q.Granularity,
		Meters:         q.Meters,
		GroupBy:        q.GroupBy,
		Services:       q.Services,
	})
}

// ListMeters returns the meters usage is recorded for, with each one's base
// unit. The Project is only the authorization target.
func (c *Client) ListMeters(ctx context.Context, projectID string) ([]*meteringv1.Meter, error) {
	resp, err := c.svc.ListMeters(ctx, &meteringv1.ListMetersRequest{ProjectId: projectID})
	if err != nil {
		return nil, err
	}
	return resp.Meters, nil
}
