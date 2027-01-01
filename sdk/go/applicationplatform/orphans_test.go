package applicationplatform_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

type mockAdminServer struct {
	applicationv1.UnimplementedApplicationPlatformAdminServiceServer
	listOrphanedResources func(context.Context, *applicationv1.ListOrphanedResourcesRequest) (*applicationv1.ListOrphanedResourcesResponse, error)
}

func (m *mockAdminServer) ListOrphanedResources(ctx context.Context, req *applicationv1.ListOrphanedResourcesRequest) (*applicationv1.ListOrphanedResourcesResponse, error) {
	return m.listOrphanedResources(ctx, req)
}

func TestListOrphanedResources_ReturnsTheServerResponseUnchanged(t *testing.T) {
	// Arrange
	want := &applicationv1.ListOrphanedResourcesResponse{
		Resources: []*applicationv1.OrphanedResource{{Kind: "Application", Name: "web-1", ClusterId: "west", ProjectMissing: true}},
		Counts:    []*applicationv1.OrphanKindCount{{Kind: "Application", Count: 1}},
		Truncated: true,
	}
	client := newTestClient(t, &mockAdminServer{
		listOrphanedResources: func(context.Context, *applicationv1.ListOrphanedResourcesRequest) (*applicationv1.ListOrphanedResourcesResponse, error) {
			return want, nil
		},
	})

	// Act
	got, err := client.ListOrphanedResources(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("ListOrphanedResources: %v", err)
	}
	if len(got.GetResources()) != 1 || got.GetResources()[0].GetName() != "web-1" || got.GetResources()[0].GetClusterId() != "west" || !got.GetResources()[0].GetProjectMissing() {
		t.Errorf("resources = %v, want the server's orphan", got.GetResources())
	}
	if !got.GetTruncated() || got.GetCounts()[0].GetCount() != 1 {
		t.Errorf("truncated/counts = %v/%v, want them passed through", got.GetTruncated(), got.GetCounts())
	}
}

func TestListOrphanedResources_PropagatesTheServerError(t *testing.T) {
	// Arrange: an outage must surface as an error, never as an empty result.
	client := newTestClient(t, &mockAdminServer{
		listOrphanedResources: func(context.Context, *applicationv1.ListOrphanedResourcesRequest) (*applicationv1.ListOrphanedResourcesResponse, error) {
			return nil, status.Error(codes.PermissionDenied, "not an operator")
		},
	})

	// Act
	_, err := client.ListOrphanedResources(context.Background())

	// Assert
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("code = %v (err %v), want PermissionDenied", status.Code(err), err)
	}
}
