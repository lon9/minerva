package iam_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockAccessServer struct {
	iamv1.UnimplementedIamAdminServiceServer
	listPermissions    func(context.Context, *iamv1.ListPermissionsRequest) (*iamv1.ListPermissionsResponse, error)
	listAccessRequests func(context.Context, *iamv1.ListAccessRequestsRequest) (*iamv1.ListAccessRequestsResponse, error)
	approve            func(context.Context, *iamv1.ApproveAccessRequestRequest) (*iamv1.AccessRequest, error)
	reject             func(context.Context, *iamv1.RejectAccessRequestRequest) (*iamv1.AccessRequest, error)
}

func (m *mockAccessServer) ListPermissions(ctx context.Context, req *iamv1.ListPermissionsRequest) (*iamv1.ListPermissionsResponse, error) {
	return m.listPermissions(ctx, req)
}

func (m *mockAccessServer) ListAccessRequests(ctx context.Context, req *iamv1.ListAccessRequestsRequest) (*iamv1.ListAccessRequestsResponse, error) {
	return m.listAccessRequests(ctx, req)
}

func (m *mockAccessServer) ApproveAccessRequest(ctx context.Context, req *iamv1.ApproveAccessRequestRequest) (*iamv1.AccessRequest, error) {
	return m.approve(ctx, req)
}

func (m *mockAccessServer) RejectAccessRequest(ctx context.Context, req *iamv1.RejectAccessRequestRequest) (*iamv1.AccessRequest, error) {
	return m.reject(ctx, req)
}

func TestListPermissions_ReturnsTheCatalog(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockAccessServer{
		listPermissions: func(context.Context, *iamv1.ListPermissionsRequest) (*iamv1.ListPermissionsResponse, error) {
			return &iamv1.ListPermissionsResponse{Permissions: []*iamv1.Permission{{Service: "iam", PermissionKey: "iam.groups.read"}}}, nil
		},
	}, nil)

	// Act
	got, err := client.ListPermissions(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("ListPermissions: %v", err)
	}
	if len(got) != 1 || got[0].PermissionKey != "iam.groups.read" {
		t.Errorf("ListPermissions() = %v, want iam.groups.read", got)
	}
}

func TestListAccessRequests_IteratesAllPagesForTheProject(t *testing.T) {
	// Arrange
	pages := map[string]*iamv1.ListAccessRequestsResponse{
		"":     {AccessRequests: []*iamv1.AccessRequest{{AccessRequestId: "ar1"}}, NextPageToken: "next"},
		"next": {AccessRequests: []*iamv1.AccessRequest{{AccessRequestId: "ar2"}}},
	}
	var gotProjects []string
	client := newTestClient(t, &mockAccessServer{
		listAccessRequests: func(_ context.Context, req *iamv1.ListAccessRequestsRequest) (*iamv1.ListAccessRequestsResponse, error) {
			gotProjects = append(gotProjects, req.ProjectId)
			return pages[req.PageToken], nil
		},
	}, nil)

	// Act
	var ids []string
	for ar, err := range client.ListAccessRequests(context.Background(), "p1") {
		if err != nil {
			t.Fatalf("ListAccessRequests: %v", err)
		}
		ids = append(ids, ar.AccessRequestId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "ar1" || ids[1] != "ar2" {
		t.Errorf("ids = %v, want [ar1 ar2]", ids)
	}
	for _, p := range gotProjects {
		if p != "p1" {
			t.Errorf("server received ProjectId = %q, want p1", p)
		}
	}
}

func TestApproveAndRejectAccessRequest_SendTheRequestID(t *testing.T) {
	// Arrange
	var approved, rejected string
	client := newTestClient(t, &mockAccessServer{
		approve: func(_ context.Context, req *iamv1.ApproveAccessRequestRequest) (*iamv1.AccessRequest, error) {
			approved = req.AccessRequestId
			return &iamv1.AccessRequest{AccessRequestId: req.AccessRequestId, Status: iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_APPROVED}, nil
		},
		reject: func(_ context.Context, req *iamv1.RejectAccessRequestRequest) (*iamv1.AccessRequest, error) {
			rejected = req.AccessRequestId
			return &iamv1.AccessRequest{AccessRequestId: req.AccessRequestId, Status: iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_REJECTED}, nil
		},
	}, nil)

	// Act
	a, errA := client.ApproveAccessRequest(context.Background(), "ar1")
	r, errR := client.RejectAccessRequest(context.Background(), "ar2")

	// Assert
	if errA != nil || errR != nil {
		t.Fatalf("errors: approve=%v reject=%v", errA, errR)
	}
	if approved != "ar1" || rejected != "ar2" {
		t.Errorf("approved=%q rejected=%q, want ar1 / ar2", approved, rejected)
	}
	if a.Status != iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_APPROVED || r.Status != iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_REJECTED {
		t.Errorf("statuses = %v / %v", a.Status, r.Status)
	}
}

func TestApproveAccessRequest_PropagatesServerError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockAccessServer{
		approve: func(context.Context, *iamv1.ApproveAccessRequestRequest) (*iamv1.AccessRequest, error) {
			return nil, status.Error(codes.PermissionDenied, "no")
		},
	}, nil)

	// Act
	_, err := client.ApproveAccessRequest(context.Background(), "ar1")

	// Assert
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("code = %v, want PermissionDenied", status.Code(err))
	}
}
