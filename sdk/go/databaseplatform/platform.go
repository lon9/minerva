package databaseplatform

import (
	"context"
	"iter"

	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// ListDatabasesAcrossProjects lazily iterates Databases of every Project on
// every workload cluster. An empty projectID means no Project filter. A cluster
// that cannot be reached surfaces as an error, never as a shorter list.
func (c *Client) ListDatabasesAcrossProjects(ctx context.Context, projectID string) iter.Seq2[*databasev1.DatabaseSummary, error] {
	return paging.All(func(pageToken string) ([]*databasev1.DatabaseSummary, string, error) {
		resp, err := c.admin.ListDatabasesAcrossProjects(ctx, &databasev1.ListDatabasesAcrossProjectsRequest{
			ProjectId: projectID,
			PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.Databases, resp.NextPageToken, nil
	})
}

// ForceStopDatabase hibernates a Database regardless of its owner's wishes.
// reason is required; it is written to the owning Project's audit log.
func (c *Client) ForceStopDatabase(ctx context.Context, projectID, environmentID, databaseID, reason string) error {
	_, err := c.admin.ForceStopDatabase(ctx, &databasev1.ForceStopDatabaseRequest{
		ProjectId:     projectID,
		EnvironmentId: environmentID,
		DatabaseId:    databaseID,
		Reason:        reason,
	})
	return err
}
