package meteringplatform

import (
	"context"
	"io"
	"iter"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// GetOrganizationUsage returns one Organization's per-meter totals over
// [start, end), with a per-Project breakdown. An empty meters list means every
// meter. The window is rounded to UTC day boundaries by the server.
func (c *Client) GetOrganizationUsage(ctx context.Context, organizationID string, start, end time.Time, meters []string) (*meteringv1.GetOrganizationUsageResponse, error) {
	return c.admin.GetOrganizationUsage(ctx, &meteringv1.GetOrganizationUsageRequest{
		OrganizationId: organizationID,
		StartTime:      timestamppb.New(start),
		EndTime:        timestamppb.New(end),
		Meters:         meters,
	})
}

// ListUsageAcrossProjects lazily iterates every Project's usage of one meter
// over [start, end), highest usage first.
func (c *Client) ListUsageAcrossProjects(ctx context.Context, meter string, start, end time.Time) iter.Seq2[*meteringv1.ProjectMeterUsage, error] {
	return paging.All(func(pageToken string) ([]*meteringv1.ProjectMeterUsage, string, error) {
		resp, err := c.admin.ListUsageAcrossProjects(ctx, &meteringv1.ListUsageAcrossProjectsRequest{
			Meter:     meter,
			StartTime: timestamppb.New(start),
			EndTime:   timestamppb.New(end),
			PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.Projects, resp.NextPageToken, nil
	})
}

// ExportUsage opens the ExportUsage server-stream and lazily yields every
// usage record over [start, end). reason is required; it is written to the
// audit log because the export reads every tenant's rows. Ranging stops the
// stream by breaking out of the loop or cancelling ctx.
func (c *Client) ExportUsage(ctx context.Context, start, end time.Time, granularity meteringv1.Granularity, organizationID, projectID, reason string) iter.Seq2[*meteringv1.UsageRecord, error] {
	return func(yield func(*meteringv1.UsageRecord, error) bool) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()

		stream, err := c.admin.ExportUsage(ctx, &meteringv1.ExportUsageRequest{
			StartTime:      timestamppb.New(start),
			EndTime:        timestamppb.New(end),
			Granularity:    granularity,
			OrganizationId: organizationID,
			ProjectId:      projectID,
			Reason:         reason,
		})
		if err != nil {
			yield(nil, err)
			return
		}
		for {
			msg, err := stream.Recv()
			if err == io.EOF {
				return
			}
			if err != nil {
				yield(nil, err)
				return
			}
			for _, rec := range msg.Records {
				if !yield(rec, nil) {
					return
				}
			}
		}
	}
}

// GetCollectorStatus reports the usage collection health per source over the
// last 7 days: last good period and lag, failing periods, and gap counts.
func (c *Client) GetCollectorStatus(ctx context.Context) (*meteringv1.GetCollectorStatusResponse, error) {
	return c.admin.GetCollectorStatus(ctx, &meteringv1.GetCollectorStatusRequest{})
}
