package iam_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockWorkloadIdentityBindingServer struct {
	iamv1.UnimplementedIamAdminServiceServer
	create func(context.Context, *iamv1.CreateWorkloadIdentityBindingRequest) (*iamv1.WorkloadIdentityBinding, error)
	list   func(context.Context, *iamv1.ListWorkloadIdentityBindingsRequest) (*iamv1.ListWorkloadIdentityBindingsResponse, error)
	del    func(context.Context, *iamv1.DeleteWorkloadIdentityBindingRequest) (*iamv1.DeleteWorkloadIdentityBindingResponse, error)
}

func (m *mockWorkloadIdentityBindingServer) CreateWorkloadIdentityBinding(ctx context.Context, req *iamv1.CreateWorkloadIdentityBindingRequest) (*iamv1.WorkloadIdentityBinding, error) {
	return m.create(ctx, req)
}

func (m *mockWorkloadIdentityBindingServer) ListWorkloadIdentityBindings(ctx context.Context, req *iamv1.ListWorkloadIdentityBindingsRequest) (*iamv1.ListWorkloadIdentityBindingsResponse, error) {
	return m.list(ctx, req)
}

func (m *mockWorkloadIdentityBindingServer) DeleteWorkloadIdentityBinding(ctx context.Context, req *iamv1.DeleteWorkloadIdentityBindingRequest) (*iamv1.DeleteWorkloadIdentityBindingResponse, error) {
	return m.del(ctx, req)
}

func TestCreateJobWorkloadIdentityBinding_SendsTheJobIDAndNoOtherWorkload(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CreateWorkloadIdentityBindingRequest
	mock := &mockWorkloadIdentityBindingServer{
		create: func(_ context.Context, req *iamv1.CreateWorkloadIdentityBindingRequest) (*iamv1.WorkloadIdentityBinding, error) {
			gotReq = req
			return &iamv1.WorkloadIdentityBinding{WorkloadIdentityBindingId: "b1", ServiceAccountId: req.ServiceAccountId, Subject: "system:serviceaccount:env-e1:job-1"}, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	got, err := client.CreateJobWorkloadIdentityBinding(context.Background(), "p1", "sa1", "e1", "job-1")

	// Assert
	if err != nil {
		t.Fatalf("CreateJobWorkloadIdentityBinding: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.ServiceAccountId != "sa1" || gotReq.EnvironmentId != "e1" || gotReq.JobId != "job-1" {
		t.Errorf("request = %+v, want p1/sa1/e1/job-1", gotReq)
	}
	if gotReq.ApplicationId != "" || gotReq.FunctionId != "" {
		t.Errorf("request = %+v, want no application_id or function_id", gotReq)
	}
	if got.WorkloadIdentityBindingId != "b1" {
		t.Errorf("binding id = %q, want b1", got.WorkloadIdentityBindingId)
	}
}

func TestCreateWorkloadIdentityBinding_SendsAllIDsAndReturnsBinding(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CreateWorkloadIdentityBindingRequest
	mock := &mockWorkloadIdentityBindingServer{
		create: func(_ context.Context, req *iamv1.CreateWorkloadIdentityBindingRequest) (*iamv1.WorkloadIdentityBinding, error) {
			gotReq = req
			return &iamv1.WorkloadIdentityBinding{WorkloadIdentityBindingId: "b1", ServiceAccountId: req.ServiceAccountId, Subject: "system:serviceaccount:env-e1:app1"}, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	got, err := client.CreateWorkloadIdentityBinding(context.Background(), "p1", "sa1", "e1", "app1")

	// Assert
	if err != nil {
		t.Fatalf("CreateWorkloadIdentityBinding: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.ServiceAccountId != "sa1" || gotReq.EnvironmentId != "e1" || gotReq.ApplicationId != "app1" {
		t.Errorf("server received %+v, want p1/sa1/e1/app1", gotReq)
	}
	if got.WorkloadIdentityBindingId != "b1" {
		t.Errorf("Id = %q, want b1", got.WorkloadIdentityBindingId)
	}
}

func TestListWorkloadIdentityBindings_ReturnsBindingsForServiceAccount(t *testing.T) {
	// Arrange
	var gotReq *iamv1.ListWorkloadIdentityBindingsRequest
	mock := &mockWorkloadIdentityBindingServer{
		list: func(_ context.Context, req *iamv1.ListWorkloadIdentityBindingsRequest) (*iamv1.ListWorkloadIdentityBindingsResponse, error) {
			gotReq = req
			return &iamv1.ListWorkloadIdentityBindingsResponse{Bindings: []*iamv1.WorkloadIdentityBinding{{WorkloadIdentityBindingId: "b1"}, {WorkloadIdentityBindingId: "b2"}}}, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	got, err := client.ListWorkloadIdentityBindings(context.Background(), "p1", "sa1")

	// Assert
	if err != nil {
		t.Fatalf("ListWorkloadIdentityBindings: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.ServiceAccountId != "sa1" {
		t.Errorf("server received %+v, want p1/sa1", gotReq)
	}
	if len(got) != 2 || got[0].WorkloadIdentityBindingId != "b1" || got[1].WorkloadIdentityBindingId != "b2" {
		t.Errorf("bindings = %v, want b1,b2", got)
	}
}

func TestDeleteWorkloadIdentityBinding_SendsBindingID(t *testing.T) {
	// Arrange
	var gotReq *iamv1.DeleteWorkloadIdentityBindingRequest
	mock := &mockWorkloadIdentityBindingServer{
		del: func(_ context.Context, req *iamv1.DeleteWorkloadIdentityBindingRequest) (*iamv1.DeleteWorkloadIdentityBindingResponse, error) {
			gotReq = req
			return &iamv1.DeleteWorkloadIdentityBindingResponse{}, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	err := client.DeleteWorkloadIdentityBinding(context.Background(), "b1")

	// Assert
	if err != nil {
		t.Fatalf("DeleteWorkloadIdentityBinding: %v", err)
	}
	if gotReq.WorkloadIdentityBindingId != "b1" {
		t.Errorf("BindingId = %q, want b1", gotReq.WorkloadIdentityBindingId)
	}
}

func TestCreateWorkloadIdentityBinding_PropagatesServerError(t *testing.T) {
	// Arrange
	mock := &mockWorkloadIdentityBindingServer{
		create: func(context.Context, *iamv1.CreateWorkloadIdentityBindingRequest) (*iamv1.WorkloadIdentityBinding, error) {
			return nil, status.Error(codes.PermissionDenied, "not your application")
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	_, err := client.CreateWorkloadIdentityBinding(context.Background(), "p1", "sa1", "e1", "app1")

	// Assert
	if status.Code(err) != codes.PermissionDenied {
		t.Errorf("code = %v, want PermissionDenied", status.Code(err))
	}
}
