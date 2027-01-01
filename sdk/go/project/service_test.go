package project_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type mockServiceServer struct {
	projectv1.UnimplementedProjectServiceServer
	enableService       func(context.Context, *projectv1.EnableServiceRequest) (*projectv1.EnableServiceResponse, error)
	disableService      func(context.Context, *projectv1.DisableServiceRequest) (*projectv1.DisableServiceResponse, error)
	listEnabledServices func(context.Context, *projectv1.ListEnabledServicesRequest) (*projectv1.ListEnabledServicesResponse, error)
}

func (m *mockServiceServer) EnableService(ctx context.Context, req *projectv1.EnableServiceRequest) (*projectv1.EnableServiceResponse, error) {
	return m.enableService(ctx, req)
}

func (m *mockServiceServer) DisableService(ctx context.Context, req *projectv1.DisableServiceRequest) (*projectv1.DisableServiceResponse, error) {
	return m.disableService(ctx, req)
}

func (m *mockServiceServer) ListEnabledServices(ctx context.Context, req *projectv1.ListEnabledServicesRequest) (*projectv1.ListEnabledServicesResponse, error) {
	return m.listEnabledServices(ctx, req)
}

func TestEnableService_SendsProjectIDAndServiceName(t *testing.T) {
	// Arrange
	var gotReq *projectv1.EnableServiceRequest
	mock := &mockServiceServer{
		enableService: func(_ context.Context, req *projectv1.EnableServiceRequest) (*projectv1.EnableServiceResponse, error) {
			gotReq = req
			return &projectv1.EnableServiceResponse{EnabledService: &projectv1.EnabledService{ProjectId: req.ProjectId, ServiceName: req.ServiceName}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.EnableService(context.Background(), "p1", "application")

	// Assert
	if err != nil {
		t.Fatalf("EnableService: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.ServiceName != "application" {
		t.Errorf("server received %+v, want ProjectId=p1 ServiceName=application", gotReq)
	}
	if got.ServiceName != "application" {
		t.Errorf("EnableService().ServiceName = %q, want application", got.ServiceName)
	}
}

func TestEnableService_PropagatesServerError(t *testing.T) {
	// Arrange
	mock := &mockServiceServer{
		enableService: func(context.Context, *projectv1.EnableServiceRequest) (*projectv1.EnableServiceResponse, error) {
			return nil, status.Error(codes.PermissionDenied, "no")
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.EnableService(context.Background(), "p1", "application")

	// Assert
	if status.Code(err) != codes.PermissionDenied {
		t.Errorf("code = %v, want PermissionDenied", status.Code(err))
	}
}

func TestDisableService_SendsProjectIDAndServiceName(t *testing.T) {
	// Arrange
	var gotReq *projectv1.DisableServiceRequest
	mock := &mockServiceServer{
		disableService: func(_ context.Context, req *projectv1.DisableServiceRequest) (*projectv1.DisableServiceResponse, error) {
			gotReq = req
			return &projectv1.DisableServiceResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.DisableService(context.Background(), "p1", "build")

	// Assert
	if err != nil {
		t.Fatalf("DisableService: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.ServiceName != "build" {
		t.Errorf("server received %+v, want ProjectId=p1 ServiceName=build", gotReq)
	}
}

func TestListEnabledServices_ReturnsServices(t *testing.T) {
	// Arrange
	mock := &mockServiceServer{
		listEnabledServices: func(_ context.Context, req *projectv1.ListEnabledServicesRequest) (*projectv1.ListEnabledServicesResponse, error) {
			if req.ProjectId != "p1" {
				t.Errorf("ProjectId = %q, want p1", req.ProjectId)
			}
			return &projectv1.ListEnabledServicesResponse{EnabledServices: []*projectv1.EnabledService{{ServiceName: "application"}, {ServiceName: "build"}}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.ListEnabledServices(context.Background(), "p1")

	// Assert
	if err != nil {
		t.Fatalf("ListEnabledServices: %v", err)
	}
	if len(got) != 2 || got[0].ServiceName != "application" {
		t.Errorf("got %+v, want [application build]", got)
	}
}
