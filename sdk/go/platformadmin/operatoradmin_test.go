package platformadmin_test

import (
	"context"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockOperatorAdminServer struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer
	whoAmI         func(context.Context, *iamv1.WhoAmIRequest) (*iamv1.WhoAmIResponse, error)
	grantOperator  func(context.Context, *iamv1.GrantOperatorRequest) (*iamv1.GrantOperatorResponse, error)
	revokeOperator func(context.Context, *iamv1.RevokeOperatorRequest) (*iamv1.RevokeOperatorResponse, error)
	listOperators  func(context.Context, *iamv1.ListOperatorsRequest) (*iamv1.ListOperatorsResponse, error)
}

func (m *mockOperatorAdminServer) WhoAmI(ctx context.Context, req *iamv1.WhoAmIRequest) (*iamv1.WhoAmIResponse, error) {
	return m.whoAmI(ctx, req)
}

func (m *mockOperatorAdminServer) GrantOperator(ctx context.Context, req *iamv1.GrantOperatorRequest) (*iamv1.GrantOperatorResponse, error) {
	return m.grantOperator(ctx, req)
}

func (m *mockOperatorAdminServer) RevokeOperator(ctx context.Context, req *iamv1.RevokeOperatorRequest) (*iamv1.RevokeOperatorResponse, error) {
	return m.revokeOperator(ctx, req)
}

func (m *mockOperatorAdminServer) ListOperators(ctx context.Context, req *iamv1.ListOperatorsRequest) (*iamv1.ListOperatorsResponse, error) {
	return m.listOperators(ctx, req)
}

func TestWhoAmI_ReturnsUserIDAndOperatorFlag(t *testing.T) {
	// Arrange
	mock := &mockOperatorAdminServer{
		whoAmI: func(_ context.Context, req *iamv1.WhoAmIRequest) (*iamv1.WhoAmIResponse, error) {
			return &iamv1.WhoAmIResponse{UserId: "u1", IsOperator: true}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.WhoAmI(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("WhoAmI: %v", err)
	}
	if got.UserId != "u1" || !got.IsOperator {
		t.Errorf("WhoAmI() = %+v, want UserId=u1 IsOperator=true", got)
	}
}

func TestGrantOperator_SendsUserID(t *testing.T) {
	// Arrange
	var gotReq *iamv1.GrantOperatorRequest
	mock := &mockOperatorAdminServer{
		grantOperator: func(_ context.Context, req *iamv1.GrantOperatorRequest) (*iamv1.GrantOperatorResponse, error) {
			gotReq = req
			return &iamv1.GrantOperatorResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.GrantOperator(context.Background(), "u1")

	// Assert
	if err != nil {
		t.Fatalf("GrantOperator: %v", err)
	}
	if gotReq.UserId != "u1" {
		t.Errorf("server received UserId = %q, want %q", gotReq.UserId, "u1")
	}
}

func TestRevokeOperator_SendsUserID(t *testing.T) {
	// Arrange
	var gotReq *iamv1.RevokeOperatorRequest
	mock := &mockOperatorAdminServer{
		revokeOperator: func(_ context.Context, req *iamv1.RevokeOperatorRequest) (*iamv1.RevokeOperatorResponse, error) {
			gotReq = req
			return &iamv1.RevokeOperatorResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.RevokeOperator(context.Background(), "u1")

	// Assert
	if err != nil {
		t.Fatalf("RevokeOperator: %v", err)
	}
	if gotReq.UserId != "u1" {
		t.Errorf("server received UserId = %q, want %q", gotReq.UserId, "u1")
	}
}

func TestListOperators_IteratesAllPages(t *testing.T) {
	// Arrange
	calls := 0
	mock := &mockOperatorAdminServer{
		listOperators: func(_ context.Context, req *iamv1.ListOperatorsRequest) (*iamv1.ListOperatorsResponse, error) {
			calls++
			if req.PageToken == "" {
				return &iamv1.ListOperatorsResponse{UserIds: []string{"u1"}, NextPageToken: "page2"}, nil
			}
			return &iamv1.ListOperatorsResponse{UserIds: []string{"u2"}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var gotIDs []string
	for id, err := range client.ListOperators(context.Background()) {
		if err != nil {
			t.Fatalf("ListOperators: %v", err)
		}
		gotIDs = append(gotIDs, id)
	}

	// Assert
	if calls != 2 {
		t.Errorf("server called %d times, want 2 (one per page)", calls)
	}
	if len(gotIDs) != 2 || gotIDs[0] != "u1" || gotIDs[1] != "u2" {
		t.Errorf("ListOperators() = %v, want [u1 u2]", gotIDs)
	}
}
