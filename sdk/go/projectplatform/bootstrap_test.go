package projectplatform_test

import (
	"context"
	"testing"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type mockBootstrapServer struct {
	projectv1.UnimplementedProjectPlatformAdminServiceServer
	enableCoreServicesForInternalProject func(context.Context, *projectv1.EnableCoreServicesForInternalProjectRequest) (*projectv1.EnableCoreServicesForInternalProjectResponse, error)
}

func (m *mockBootstrapServer) EnableCoreServicesForInternalProject(ctx context.Context, req *projectv1.EnableCoreServicesForInternalProjectRequest) (*projectv1.EnableCoreServicesForInternalProjectResponse, error) {
	return m.enableCoreServicesForInternalProject(ctx, req)
}

func TestEnableCoreServicesForInternalProject_ReturnsTheServerResponse(t *testing.T) {
	// Arrange
	calls := 0
	mock := &mockBootstrapServer{
		enableCoreServicesForInternalProject: func(context.Context, *projectv1.EnableCoreServicesForInternalProjectRequest) (*projectv1.EnableCoreServicesForInternalProjectResponse, error) {
			calls++
			return &projectv1.EnableCoreServicesForInternalProjectResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.EnableCoreServicesForInternalProject(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("EnableCoreServicesForInternalProject: %v", err)
	}
	if calls != 1 {
		t.Fatalf("server calls = %d, want 1", calls)
	}
}
