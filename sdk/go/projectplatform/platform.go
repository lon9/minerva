package projectplatform

import (
	"context"
	"iter"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// GetProjectState reports whether a Project is fully deleted (the DELETED
// tombstone) and which workload cluster it runs on. An unknown project_id
// returns deleted=false rather than an error.
func (c *Client) GetProjectState(ctx context.Context, projectID string) (*projectv1.GetProjectStateResponse, error) {
	return c.admin.GetProjectState(ctx, &projectv1.GetProjectStateRequest{ProjectId: projectID})
}

// FindMissingResources returns the given Project and Environment IDs that do
// not exist (or, for Projects, are deleted). At most 500 IDs per list.
func (c *Client) FindMissingResources(ctx context.Context, projectIDs, environmentIDs []string) (*projectv1.FindMissingResourcesResponse, error) {
	return c.admin.FindMissingResources(ctx, &projectv1.FindMissingResourcesRequest{
		ProjectIds: projectIDs, EnvironmentIds: environmentIDs,
	})
}

// GetProjectOrganizations resolves each Project's owning Organization in one
// batch (project_id -> organization_id). Unknown owners are omitted.
func (c *Client) GetProjectOrganizations(ctx context.Context, projectIDs []string) (*projectv1.GetProjectOrganizationsResponse, error) {
	return c.admin.GetProjectOrganizations(ctx, &projectv1.GetProjectOrganizationsRequest{ProjectIds: projectIDs})
}

// RetryProjectDeletionTask puts one FAILED deletion task back to PENDING with
// its attempts reset.
func (c *Client) RetryProjectDeletionTask(ctx context.Context, projectID, serviceName string) error {
	_, err := c.admin.RetryProjectDeletionTask(ctx, &projectv1.RetryProjectDeletionTaskRequest{
		ProjectId: projectID, ServiceName: serviceName,
	})
	return err
}

// SkipProjectDeletionTask marks one FAILED deletion task SKIPPED. reason is
// required and recorded in the audit log.
func (c *Client) SkipProjectDeletionTask(ctx context.Context, projectID, serviceName, reason string) error {
	_, err := c.admin.SkipProjectDeletionTask(ctx, &projectv1.SkipProjectDeletionTaskRequest{
		ProjectId: projectID, ServiceName: serviceName, Reason: reason,
	})
	return err
}

// GetProjectDeletion returns one Project's deletion state, timestamps, tasks
// and dependency edges.
func (c *Client) GetProjectDeletion(ctx context.Context, projectID string) (*projectv1.GetProjectDeletionResponse, error) {
	return c.admin.GetProjectDeletion(ctx, &projectv1.GetProjectDeletionRequest{ProjectId: projectID})
}

// ListProjectDeletions lazily iterates Projects being deleted, filtered by
// stateFilter (empty means every deletion state).
func (c *Client) ListProjectDeletions(ctx context.Context, stateFilter ...projectv1.ProjectState) iter.Seq2[*projectv1.ProjectDeletionSummary, error] {
	return paging.All(func(pageToken string) ([]*projectv1.ProjectDeletionSummary, string, error) {
		resp, err := c.admin.ListProjectDeletions(ctx, &projectv1.ListProjectDeletionsRequest{
			StateFilter: stateFilter, PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.GetDeletions(), resp.GetNextPageToken(), nil
	})
}

// ListClusters returns every registered workload cluster in registration
// order. The server does not page this list.
func (c *Client) ListClusters(ctx context.Context) ([]*projectv1.ClusterInfo, error) {
	resp, err := c.admin.ListClusters(ctx, &projectv1.ListClustersRequest{})
	if err != nil {
		return nil, err
	}
	return resp.GetClusters(), nil
}

// SetClusterState moves a workload cluster to STANDBY, ACTIVE or DRAINING and
// returns it. Becoming ACTIVE needs a current acceptance check. Operators only.
func (c *Client) SetClusterState(ctx context.Context, clusterID, state string) (*projectv1.ClusterInfo, error) {
	resp, err := c.admin.SetClusterState(ctx, &projectv1.SetClusterStateRequest{ClusterId: clusterID, State: state})
	if err != nil {
		return nil, err
	}
	return resp.GetCluster(), nil
}

// UpdateClusterLimits changes the lines req.UpdateMask names (placement_units,
// capacity_units, function_placement, function_capacity), taking their new
// values from req.Resource; the lines it leaves out stay as they are. It
// returns the cluster. Operators only.
func (c *Client) UpdateClusterLimits(ctx context.Context, req *projectv1.UpdateClusterLimitsRequest) (*projectv1.ClusterInfo, error) {
	resp, err := c.admin.UpdateClusterLimits(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.GetCluster(), nil
}

// RecordClusterVerification records that the cluster passed the acceptance
// check run while its connection_fingerprint was fingerprint. Call it only after
// the checks really passed: the Platform does not repeat them. Operators only.
func (c *Client) RecordClusterVerification(ctx context.Context, clusterID, fingerprint string) (*projectv1.ClusterInfo, error) {
	resp, err := c.admin.RecordClusterVerification(ctx, &projectv1.RecordClusterVerificationRequest{
		ClusterId: clusterID, ConnectionFingerprint: fingerprint,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetCluster(), nil
}

// RemoveCluster takes a STANDBY cluster that never had a Project out of the
// registry. It deletes the registration only: while project-admin's cluster
// list has the cluster it is refused. Operators only.
func (c *Client) RemoveCluster(ctx context.Context, clusterID string) error {
	_, err := c.admin.RemoveCluster(ctx, &projectv1.RemoveClusterRequest{ClusterId: clusterID})
	return err
}

// ListFiringAlerts returns the alerts Alertmanager reports as firing now,
// without the Watchdog heartbeat. Operators only.
func (c *Client) ListFiringAlerts(ctx context.Context) ([]*projectv1.FiringAlert, error) {
	resp, err := c.admin.ListFiringAlerts(ctx, &projectv1.ListFiringAlertsRequest{})
	if err != nil {
		return nil, err
	}
	return resp.GetAlerts(), nil
}

// ReserveQuota reserves (delta > 0) or returns (delta < 0) quota of kind for
// a Project. Trusted system services only.
func (c *Client) ReserveQuota(ctx context.Context, projectID, kind string, delta int32) (*projectv1.ReserveQuotaResponse, error) {
	return c.admin.ReserveQuota(ctx, &projectv1.ReserveQuotaRequest{ProjectId: projectID, Kind: kind, Delta: delta})
}

// ListProjectIdsByOrganization returns one page of the ids of the Projects an
// Organization owns, deleted ones included (page_size at most 500; pass the
// returned next_page_token to continue). Trusted system services only.
func (c *Client) ListProjectIdsByOrganization(ctx context.Context, organizationID string, pageSize int32, pageToken string) (*projectv1.ListProjectIdsByOrganizationResponse, error) {
	return c.admin.ListProjectIdsByOrganization(ctx, &projectv1.ListProjectIdsByOrganizationRequest{
		OrganizationId: organizationID, PageSize: pageSize, PageToken: pageToken,
	})
}
