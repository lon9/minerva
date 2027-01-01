package platformadmin_test

import (
	"context"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockInternalServiceAccountServer struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer
	createInternalServiceAccount func(context.Context, *iamv1.CreateInternalServiceAccountRequest) (*iamv1.CreateInternalServiceAccountResponse, error)
	listInternalServiceAccounts  func(context.Context, *iamv1.ListInternalServiceAccountsRequest) (*iamv1.ListInternalServiceAccountsResponse, error)
	rotateServiceAccountSecret   func(context.Context, *iamv1.RotateServiceAccountSecretRequest) (*iamv1.RotateServiceAccountSecretResponse, error)
}

func (m *mockInternalServiceAccountServer) CreateInternalServiceAccount(ctx context.Context, req *iamv1.CreateInternalServiceAccountRequest) (*iamv1.CreateInternalServiceAccountResponse, error) {
	return m.createInternalServiceAccount(ctx, req)
}

func (m *mockInternalServiceAccountServer) ListInternalServiceAccounts(ctx context.Context, req *iamv1.ListInternalServiceAccountsRequest) (*iamv1.ListInternalServiceAccountsResponse, error) {
	return m.listInternalServiceAccounts(ctx, req)
}

func (m *mockInternalServiceAccountServer) RotateServiceAccountSecret(ctx context.Context, req *iamv1.RotateServiceAccountSecretRequest) (*iamv1.RotateServiceAccountSecretResponse, error) {
	return m.rotateServiceAccountSecret(ctx, req)
}

func TestCreateInternalServiceAccount_SendsName(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CreateInternalServiceAccountRequest
	mock := &mockInternalServiceAccountServer{
		createInternalServiceAccount: func(_ context.Context, req *iamv1.CreateInternalServiceAccountRequest) (*iamv1.CreateInternalServiceAccountResponse, error) {
			gotReq = req
			return &iamv1.CreateInternalServiceAccountResponse{ServiceAccount: &iamv1.ServiceAccount{ServiceAccountId: "sa1"}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.CreateInternalServiceAccount(context.Background(), "audit-log-service")

	// Assert
	if err != nil {
		t.Fatalf("CreateInternalServiceAccount: %v", err)
	}
	if gotReq.Name != "audit-log-service" {
		t.Errorf("server received Name = %q, want %q", gotReq.Name, "audit-log-service")
	}
	if got.ServiceAccount.ServiceAccountId != "sa1" {
		t.Errorf("CreateInternalServiceAccount().ServiceAccount.Id = %q, want %q", got.ServiceAccount.ServiceAccountId, "sa1")
	}
}

func TestListInternalServiceAccounts_IteratesAllPages(t *testing.T) {
	// Arrange
	calls := 0
	mock := &mockInternalServiceAccountServer{
		listInternalServiceAccounts: func(_ context.Context, req *iamv1.ListInternalServiceAccountsRequest) (*iamv1.ListInternalServiceAccountsResponse, error) {
			calls++
			if req.PageToken == "" {
				return &iamv1.ListInternalServiceAccountsResponse{
					ServiceAccounts: []*iamv1.ServiceAccount{{ServiceAccountId: "sa1"}},
					NextPageToken:   "page2",
				}, nil
			}
			return &iamv1.ListInternalServiceAccountsResponse{ServiceAccounts: []*iamv1.ServiceAccount{{ServiceAccountId: "sa2"}}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var gotIDs []string
	for sa, err := range client.ListInternalServiceAccounts(context.Background()) {
		if err != nil {
			t.Fatalf("ListInternalServiceAccounts: %v", err)
		}
		gotIDs = append(gotIDs, sa.ServiceAccountId)
	}

	// Assert
	if calls != 2 {
		t.Errorf("server called %d times, want 2 (one per page)", calls)
	}
	if len(gotIDs) != 2 || gotIDs[0] != "sa1" || gotIDs[1] != "sa2" {
		t.Errorf("ListInternalServiceAccounts() = %v, want [sa1 sa2]", gotIDs)
	}
}

func TestRotateServiceAccountSecret_SendsServiceAccountID(t *testing.T) {
	// Arrange
	var gotReq *iamv1.RotateServiceAccountSecretRequest
	mock := &mockInternalServiceAccountServer{
		rotateServiceAccountSecret: func(_ context.Context, req *iamv1.RotateServiceAccountSecretRequest) (*iamv1.RotateServiceAccountSecretResponse, error) {
			gotReq = req
			return &iamv1.RotateServiceAccountSecretResponse{ClientSecret: "new-secret"}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.RotateServiceAccountSecret(context.Background(), "sa1")

	// Assert
	if err != nil {
		t.Fatalf("RotateServiceAccountSecret: %v", err)
	}
	if gotReq.ServiceAccountId != "sa1" {
		t.Errorf("server received ServiceAccountId = %q, want %q", gotReq.ServiceAccountId, "sa1")
	}
	if got.ClientSecret != "new-secret" {
		t.Errorf("RotateServiceAccountSecret().ClientSecret = %q, want %q", got.ClientSecret, "new-secret")
	}
}
