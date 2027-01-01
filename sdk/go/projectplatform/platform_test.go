package projectplatform_test

import (
	"context"
	"testing"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// mockPlatformServer embeds the Unimplemented server so each test overrides
// only the RPCs it exercises.
type mockPlatformServer struct {
	projectv1.UnimplementedProjectPlatformAdminServiceServer
	getState      func(*projectv1.GetProjectStateRequest) (*projectv1.GetProjectStateResponse, error)
	findMissing   func(*projectv1.FindMissingResourcesRequest) (*projectv1.FindMissingResourcesResponse, error)
	getOrgs       func(*projectv1.GetProjectOrganizationsRequest) (*projectv1.GetProjectOrganizationsResponse, error)
	retry         func(*projectv1.RetryProjectDeletionTaskRequest) (*projectv1.RetryProjectDeletionTaskResponse, error)
	skip          func(*projectv1.SkipProjectDeletionTaskRequest) (*projectv1.SkipProjectDeletionTaskResponse, error)
	getDeletion   func(*projectv1.GetProjectDeletionRequest) (*projectv1.GetProjectDeletionResponse, error)
	listDeletions func(*projectv1.ListProjectDeletionsRequest) (*projectv1.ListProjectDeletionsResponse, error)
	listClusters  func(*projectv1.ListClustersRequest) (*projectv1.ListClustersResponse, error)
	reserveQuota  func(*projectv1.ReserveQuotaRequest) (*projectv1.ReserveQuotaResponse, error)
}

func (m *mockPlatformServer) GetProjectState(_ context.Context, r *projectv1.GetProjectStateRequest) (*projectv1.GetProjectStateResponse, error) {
	return m.getState(r)
}
func (m *mockPlatformServer) FindMissingResources(_ context.Context, r *projectv1.FindMissingResourcesRequest) (*projectv1.FindMissingResourcesResponse, error) {
	return m.findMissing(r)
}
func (m *mockPlatformServer) GetProjectOrganizations(_ context.Context, r *projectv1.GetProjectOrganizationsRequest) (*projectv1.GetProjectOrganizationsResponse, error) {
	return m.getOrgs(r)
}
func (m *mockPlatformServer) RetryProjectDeletionTask(_ context.Context, r *projectv1.RetryProjectDeletionTaskRequest) (*projectv1.RetryProjectDeletionTaskResponse, error) {
	return m.retry(r)
}
func (m *mockPlatformServer) SkipProjectDeletionTask(_ context.Context, r *projectv1.SkipProjectDeletionTaskRequest) (*projectv1.SkipProjectDeletionTaskResponse, error) {
	return m.skip(r)
}
func (m *mockPlatformServer) GetProjectDeletion(_ context.Context, r *projectv1.GetProjectDeletionRequest) (*projectv1.GetProjectDeletionResponse, error) {
	return m.getDeletion(r)
}
func (m *mockPlatformServer) ListProjectDeletions(_ context.Context, r *projectv1.ListProjectDeletionsRequest) (*projectv1.ListProjectDeletionsResponse, error) {
	return m.listDeletions(r)
}
func (m *mockPlatformServer) ListClusters(_ context.Context, r *projectv1.ListClustersRequest) (*projectv1.ListClustersResponse, error) {
	return m.listClusters(r)
}
func (m *mockPlatformServer) ReserveQuota(_ context.Context, r *projectv1.ReserveQuotaRequest) (*projectv1.ReserveQuotaResponse, error) {
	return m.reserveQuota(r)
}

func TestGetProjectState_SendsProjectIDAndReturnsState(t *testing.T) {
	// Arrange
	var got *projectv1.GetProjectStateRequest
	client := newTestClient(t, &mockPlatformServer{
		getState: func(r *projectv1.GetProjectStateRequest) (*projectv1.GetProjectStateResponse, error) {
			got = r
			return &projectv1.GetProjectStateResponse{Deleted: true, ClusterId: "cluster-a"}, nil
		},
	})

	// Act
	resp, err := client.GetProjectState(context.Background(), "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("GetProjectState: %v", err)
	}
	if got.GetProjectId() != "proj-1" {
		t.Fatalf("project_id = %q, want proj-1", got.GetProjectId())
	}
	if !resp.GetDeleted() || resp.GetClusterId() != "cluster-a" {
		t.Fatalf("response = %v", resp)
	}
}

func TestFindMissingResources_PassesBothIDListsThrough(t *testing.T) {
	// Arrange
	var got *projectv1.FindMissingResourcesRequest
	client := newTestClient(t, &mockPlatformServer{
		findMissing: func(r *projectv1.FindMissingResourcesRequest) (*projectv1.FindMissingResourcesResponse, error) {
			got = r
			return &projectv1.FindMissingResourcesResponse{MissingProjectIds: []string{"p2"}, MissingEnvironmentIds: []string{"e9"}}, nil
		},
	})

	// Act
	resp, err := client.FindMissingResources(context.Background(), []string{"p1", "p2"}, []string{"e9"})

	// Assert
	if err != nil {
		t.Fatalf("FindMissingResources: %v", err)
	}
	if len(got.GetProjectIds()) != 2 || got.GetEnvironmentIds()[0] != "e9" {
		t.Fatalf("request = %v", got)
	}
	if resp.GetMissingProjectIds()[0] != "p2" || resp.GetMissingEnvironmentIds()[0] != "e9" {
		t.Fatalf("response = %v", resp)
	}
}

func TestGetProjectOrganizations_SendsIDsAndReturnsMap(t *testing.T) {
	// Arrange
	var got *projectv1.GetProjectOrganizationsRequest
	client := newTestClient(t, &mockPlatformServer{
		getOrgs: func(r *projectv1.GetProjectOrganizationsRequest) (*projectv1.GetProjectOrganizationsResponse, error) {
			got = r
			return &projectv1.GetProjectOrganizationsResponse{OrganizationIds: map[string]string{"p1": "org-1"}}, nil
		},
	})

	// Act
	resp, err := client.GetProjectOrganizations(context.Background(), []string{"p1"})

	// Assert
	if err != nil {
		t.Fatalf("GetProjectOrganizations: %v", err)
	}
	if got.GetProjectIds()[0] != "p1" {
		t.Fatalf("project_ids = %v", got.GetProjectIds())
	}
	if resp.GetOrganizationIds()["p1"] != "org-1" {
		t.Fatalf("organization_ids = %v", resp.GetOrganizationIds())
	}
}

func TestRetryAndSkipProjectDeletionTask_SendTaskIdentityAndReason(t *testing.T) {
	// Arrange
	var retried *projectv1.RetryProjectDeletionTaskRequest
	var skipped *projectv1.SkipProjectDeletionTaskRequest
	client := newTestClient(t, &mockPlatformServer{
		retry: func(r *projectv1.RetryProjectDeletionTaskRequest) (*projectv1.RetryProjectDeletionTaskResponse, error) {
			retried = r
			return &projectv1.RetryProjectDeletionTaskResponse{}, nil
		},
		skip: func(r *projectv1.SkipProjectDeletionTaskRequest) (*projectv1.SkipProjectDeletionTaskResponse, error) {
			skipped = r
			return &projectv1.SkipProjectDeletionTaskResponse{}, nil
		},
	})

	// Act
	retryErr := client.RetryProjectDeletionTask(context.Background(), "proj-1", "database-admin")
	skipErr := client.SkipProjectDeletionTask(context.Background(), "proj-1", "function-admin", "backend already gone")

	// Assert
	if retryErr != nil || skipErr != nil {
		t.Fatalf("retry err = %v, skip err = %v", retryErr, skipErr)
	}
	if retried.GetProjectId() != "proj-1" || retried.GetServiceName() != "database-admin" {
		t.Fatalf("retry request = %v", retried)
	}
	if skipped.GetProjectId() != "proj-1" || skipped.GetServiceName() != "function-admin" || skipped.GetReason() != "backend already gone" {
		t.Fatalf("skip request = %v", skipped)
	}
}

func TestGetProjectDeletion_SendsProjectIDAndReturnsTasks(t *testing.T) {
	// Arrange
	var got *projectv1.GetProjectDeletionRequest
	client := newTestClient(t, &mockPlatformServer{
		getDeletion: func(r *projectv1.GetProjectDeletionRequest) (*projectv1.GetProjectDeletionResponse, error) {
			got = r
			return &projectv1.GetProjectDeletionResponse{
				State: projectv1.ProjectState_PROJECT_STATE_DELETING,
				Tasks: []*projectv1.ProjectDeletionTask{{ServiceName: "storage-admin", State: projectv1.ProjectDeletionTaskState_PROJECT_DELETION_TASK_STATE_FAILED}},
			}, nil
		},
	})

	// Act
	resp, err := client.GetProjectDeletion(context.Background(), "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("GetProjectDeletion: %v", err)
	}
	if got.GetProjectId() != "proj-1" {
		t.Fatalf("project_id = %q", got.GetProjectId())
	}
	if resp.GetState() != projectv1.ProjectState_PROJECT_STATE_DELETING || len(resp.GetTasks()) != 1 {
		t.Fatalf("response = %v", resp)
	}
}

func TestListProjectDeletions_PassesFilterAndFollowsPageTokens(t *testing.T) {
	// Arrange
	var seen []*projectv1.ListProjectDeletionsRequest
	client := newTestClient(t, &mockPlatformServer{
		listDeletions: func(r *projectv1.ListProjectDeletionsRequest) (*projectv1.ListProjectDeletionsResponse, error) {
			seen = append(seen, r)
			if r.GetPageToken() == "" {
				return &projectv1.ListProjectDeletionsResponse{Deletions: []*projectv1.ProjectDeletionSummary{{ProjectId: "p1"}}, NextPageToken: "p2"}, nil
			}
			return &projectv1.ListProjectDeletionsResponse{Deletions: []*projectv1.ProjectDeletionSummary{{ProjectId: "p2"}}}, nil
		},
	})

	// Act
	var ids []string
	for d, err := range client.ListProjectDeletions(context.Background(), projectv1.ProjectState_PROJECT_STATE_DELETING) {
		if err != nil {
			t.Fatalf("ListProjectDeletions: %v", err)
		}
		ids = append(ids, d.GetProjectId())
	}

	// Assert
	if len(ids) != 2 || ids[0] != "p1" || ids[1] != "p2" {
		t.Fatalf("ids = %v, want [p1 p2]", ids)
	}
	if len(seen) != 2 || seen[0].GetStateFilter()[0] != projectv1.ProjectState_PROJECT_STATE_DELETING {
		t.Fatalf("requests = %v", seen)
	}
}

func TestListClusters_ReturnsEveryRegisteredCluster(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockPlatformServer{
		listClusters: func(*projectv1.ListClustersRequest) (*projectv1.ListClustersResponse, error) {
			return &projectv1.ListClustersResponse{Clusters: []*projectv1.ClusterInfo{{ClusterId: "c1", State: "ACTIVE", CapacityUnits: 100}}}, nil
		},
	})

	// Act
	clusters, err := client.ListClusters(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("ListClusters: %v", err)
	}
	if len(clusters) != 1 || clusters[0].GetClusterId() != "c1" || clusters[0].GetCapacityUnits() != 100 {
		t.Fatalf("clusters = %v", clusters)
	}
}

func TestReserveQuota_SendsProjectKindAndDelta(t *testing.T) {
	// Arrange
	var got *projectv1.ReserveQuotaRequest
	client := newTestClient(t, &mockPlatformServer{
		reserveQuota: func(r *projectv1.ReserveQuotaRequest) (*projectv1.ReserveQuotaResponse, error) {
			got = r
			return &projectv1.ReserveQuotaResponse{Reserved: 3}, nil
		},
	})

	// Act
	resp, err := client.ReserveQuota(context.Background(), "proj-1", "application", 2)

	// Assert
	if err != nil {
		t.Fatalf("ReserveQuota: %v", err)
	}
	if got.GetProjectId() != "proj-1" || got.GetKind() != "application" || got.GetDelta() != 2 {
		t.Fatalf("request = %v", got)
	}
	if resp.GetReserved() != 3 {
		t.Fatalf("reserved = %d, want 3", resp.GetReserved())
	}
}
