package platformadmin_test

import (
	"context"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockAccessRequestServer struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer
	createAccessRequest   func(context.Context, *iamv1.CreateAccessRequestRequest) (*iamv1.AccessRequest, error)
	withdrawAccessRequest func(context.Context, *iamv1.WithdrawAccessRequestRequest) (*iamv1.AccessRequest, error)
	listAccessRequests    func(context.Context, *iamv1.ListPlatformAccessRequestsRequest) (*iamv1.ListAccessRequestsResponse, error)
}

func (m *mockAccessRequestServer) CreateAccessRequest(ctx context.Context, req *iamv1.CreateAccessRequestRequest) (*iamv1.AccessRequest, error) {
	return m.createAccessRequest(ctx, req)
}

func (m *mockAccessRequestServer) WithdrawAccessRequest(ctx context.Context, req *iamv1.WithdrawAccessRequestRequest) (*iamv1.AccessRequest, error) {
	return m.withdrawAccessRequest(ctx, req)
}

func (m *mockAccessRequestServer) ListAccessRequests(ctx context.Context, req *iamv1.ListPlatformAccessRequestsRequest) (*iamv1.ListAccessRequestsResponse, error) {
	return m.listAccessRequests(ctx, req)
}

func TestCreateAccessRequest_SendsProjectIDRoleIDAndReason(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CreateAccessRequestRequest
	mock := &mockAccessRequestServer{
		createAccessRequest: func(_ context.Context, req *iamv1.CreateAccessRequestRequest) (*iamv1.AccessRequest, error) {
			gotReq = req
			return &iamv1.AccessRequest{AccessRequestId: "ar1"}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.CreateAccessRequest(context.Background(), "p1", "r1", "need to debug an incident")

	// Assert
	if err != nil {
		t.Fatalf("CreateAccessRequest: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.RequestedRoleId != "r1" || gotReq.Reason != "need to debug an incident" {
		t.Errorf("server received %+v, want ProjectId=p1 RequestedRoleId=r1 Reason set", gotReq)
	}
	if got.AccessRequestId != "ar1" {
		t.Errorf("CreateAccessRequest().Id = %q, want %q", got.AccessRequestId, "ar1")
	}
}

func TestWithdrawAccessRequest_SendsAccessRequestID(t *testing.T) {
	// Arrange
	var gotReq *iamv1.WithdrawAccessRequestRequest
	mock := &mockAccessRequestServer{
		withdrawAccessRequest: func(_ context.Context, req *iamv1.WithdrawAccessRequestRequest) (*iamv1.AccessRequest, error) {
			gotReq = req
			return &iamv1.AccessRequest{AccessRequestId: "ar1"}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.WithdrawAccessRequest(context.Background(), "ar1")

	// Assert
	if err != nil {
		t.Fatalf("WithdrawAccessRequest: %v", err)
	}
	if gotReq.AccessRequestId != "ar1" {
		t.Errorf("server received AccessRequestId = %q, want %q", gotReq.AccessRequestId, "ar1")
	}
	if got.AccessRequestId != "ar1" {
		t.Errorf("WithdrawAccessRequest().Id = %q, want %q", got.AccessRequestId, "ar1")
	}
}

func TestListAccessRequests_IteratesAllPages(t *testing.T) {
	// Arrange
	calls := 0
	mock := &mockAccessRequestServer{
		listAccessRequests: func(_ context.Context, req *iamv1.ListPlatformAccessRequestsRequest) (*iamv1.ListAccessRequestsResponse, error) {
			calls++
			if req.PageToken == "" {
				return &iamv1.ListAccessRequestsResponse{
					AccessRequests: []*iamv1.AccessRequest{{AccessRequestId: "ar1"}},
					NextPageToken:  "page2",
				}, nil
			}
			return &iamv1.ListAccessRequestsResponse{AccessRequests: []*iamv1.AccessRequest{{AccessRequestId: "ar2"}}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var gotIDs []string
	for ar, err := range client.ListAccessRequests(context.Background()) {
		if err != nil {
			t.Fatalf("ListAccessRequests: %v", err)
		}
		gotIDs = append(gotIDs, ar.AccessRequestId)
	}

	// Assert
	if calls != 2 {
		t.Errorf("server called %d times, want 2 (one per page)", calls)
	}
	if len(gotIDs) != 2 || gotIDs[0] != "ar1" || gotIDs[1] != "ar2" {
		t.Errorf("ListAccessRequests() = %v, want [ar1 ar2]", gotIDs)
	}
}
