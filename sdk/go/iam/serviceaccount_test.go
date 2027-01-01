package iam_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/iam"
)

type mockServiceAccountServer struct {
	iamv1.UnimplementedIamAdminServiceServer
	createServiceAccount func(context.Context, *iamv1.CreateServiceAccountRequest) (*iamv1.CreateServiceAccountResponse, error)
	getServiceAccount    func(context.Context, *iamv1.GetServiceAccountRequest) (*iamv1.ServiceAccount, error)
	listServiceAccounts  func(context.Context, *iamv1.ListServiceAccountsRequest) (*iamv1.ListServiceAccountsResponse, error)
	deleteServiceAccount func(context.Context, *iamv1.DeleteServiceAccountRequest) (*iamv1.DeleteServiceAccountResponse, error)
	rotateKey            func(context.Context, *iamv1.RotateServiceAccountKeyRequest) (*iamv1.RotateServiceAccountKeyResponse, error)
}

func (m *mockServiceAccountServer) CreateServiceAccount(ctx context.Context, req *iamv1.CreateServiceAccountRequest) (*iamv1.CreateServiceAccountResponse, error) {
	return m.createServiceAccount(ctx, req)
}

func (m *mockServiceAccountServer) GetServiceAccount(ctx context.Context, req *iamv1.GetServiceAccountRequest) (*iamv1.ServiceAccount, error) {
	return m.getServiceAccount(ctx, req)
}

func (m *mockServiceAccountServer) ListServiceAccounts(ctx context.Context, req *iamv1.ListServiceAccountsRequest) (*iamv1.ListServiceAccountsResponse, error) {
	return m.listServiceAccounts(ctx, req)
}

func (m *mockServiceAccountServer) DeleteServiceAccount(ctx context.Context, req *iamv1.DeleteServiceAccountRequest) (*iamv1.DeleteServiceAccountResponse, error) {
	return m.deleteServiceAccount(ctx, req)
}

func (m *mockServiceAccountServer) RotateServiceAccountKey(ctx context.Context, req *iamv1.RotateServiceAccountKeyRequest) (*iamv1.RotateServiceAccountKeyResponse, error) {
	return m.rotateKey(ctx, req)
}

func TestCreateServiceAccount_SendsProjectIDAndNameReturnsSecret(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CreateServiceAccountRequest
	want := &iamv1.CreateServiceAccountResponse{
		ServiceAccount: &iamv1.ServiceAccount{ServiceAccountId: "sa1", ProjectId: "p1", Name: "ci-bot"},
		ClientId:       "client-1",
		ClientSecret:   "secret-1", // returned only at creation time (cli-sdk-design.md 6.2 章)
	}
	mock := &mockServiceAccountServer{
		createServiceAccount: func(_ context.Context, req *iamv1.CreateServiceAccountRequest) (*iamv1.CreateServiceAccountResponse, error) {
			gotReq = req
			return want, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	got, err := client.CreateServiceAccount(context.Background(), "p1", "ci-bot")

	// Assert
	if err != nil {
		t.Fatalf("CreateServiceAccount: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.Name != "ci-bot" {
		t.Errorf("server received %+v, want ProjectId=p1 Name=ci-bot", gotReq)
	}
	if got.ClientSecret != "secret-1" {
		t.Errorf("CreateServiceAccount().ClientSecret = %q, want %q", got.ClientSecret, "secret-1")
	}
}

func TestCreateServiceAccount_WithoutClientCredentialsSetsTheSkipFlag(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CreateServiceAccountRequest
	mock := &mockServiceAccountServer{
		createServiceAccount: func(_ context.Context, req *iamv1.CreateServiceAccountRequest) (*iamv1.CreateServiceAccountResponse, error) {
			gotReq = req
			return &iamv1.CreateServiceAccountResponse{ServiceAccount: &iamv1.ServiceAccount{ServiceAccountId: "sa1", ProjectId: "p1", Name: "wi-only"}}, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	got, err := client.CreateServiceAccount(context.Background(), "p1", "wi-only", iam.WithoutClientCredentials())

	// Assert
	if err != nil {
		t.Fatalf("CreateServiceAccount: %v", err)
	}
	if !gotReq.SkipClientCredentials {
		t.Errorf("server received %+v, want SkipClientCredentials=true", gotReq)
	}
	if got.ClientId != "" || got.ClientSecret != "" {
		t.Errorf("response carries client credentials %q/%q, want none", got.ClientId, got.ClientSecret)
	}
}

func TestCreateServiceAccount_DefaultsToIssuingClientCredentials(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CreateServiceAccountRequest
	mock := &mockServiceAccountServer{
		createServiceAccount: func(_ context.Context, req *iamv1.CreateServiceAccountRequest) (*iamv1.CreateServiceAccountResponse, error) {
			gotReq = req
			return &iamv1.CreateServiceAccountResponse{}, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	_, err := client.CreateServiceAccount(context.Background(), "p1", "ci-bot")

	// Assert
	if err != nil {
		t.Fatalf("CreateServiceAccount: %v", err)
	}
	if gotReq.SkipClientCredentials {
		t.Error("SkipClientCredentials = true without WithoutClientCredentials, want false")
	}
}

func TestGetServiceAccount_SendsServiceAccountID(t *testing.T) {
	// Arrange
	var gotReq *iamv1.GetServiceAccountRequest
	mock := &mockServiceAccountServer{
		getServiceAccount: func(_ context.Context, req *iamv1.GetServiceAccountRequest) (*iamv1.ServiceAccount, error) {
			gotReq = req
			return &iamv1.ServiceAccount{ServiceAccountId: req.ServiceAccountId}, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	got, err := client.GetServiceAccount(context.Background(), "sa1")

	// Assert
	if err != nil {
		t.Fatalf("GetServiceAccount: %v", err)
	}
	if gotReq.ServiceAccountId != "sa1" || got.ServiceAccountId != "sa1" {
		t.Errorf("GetServiceAccount(%q) = %+v, req=%+v", "sa1", got, gotReq)
	}
}

func TestListServiceAccounts_IteratesAllPagesForProject(t *testing.T) {
	// Arrange
	pages := map[string]*iamv1.ListServiceAccountsResponse{
		"":     {ServiceAccounts: []*iamv1.ServiceAccount{{ServiceAccountId: "sa1"}}, NextPageToken: "next"},
		"next": {ServiceAccounts: []*iamv1.ServiceAccount{{ServiceAccountId: "sa2"}}, NextPageToken: ""},
	}
	var gotProjectIDs []string
	mock := &mockServiceAccountServer{
		listServiceAccounts: func(_ context.Context, req *iamv1.ListServiceAccountsRequest) (*iamv1.ListServiceAccountsResponse, error) {
			gotProjectIDs = append(gotProjectIDs, req.ProjectId)
			return pages[req.PageToken], nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	var ids []string
	for sa, err := range client.ListServiceAccounts(context.Background(), "p1") {
		if err != nil {
			t.Fatalf("ListServiceAccounts: %v", err)
		}
		ids = append(ids, sa.ServiceAccountId)
	}

	// Assert
	if want := []string{"sa1", "sa2"}; len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] {
		t.Errorf("ListServiceAccounts() yielded %v, want %v", ids, want)
	}
	for _, pid := range gotProjectIDs {
		if pid != "p1" {
			t.Errorf("server received ProjectId = %q on every page, want %q", pid, "p1")
		}
	}
}

func TestListServiceAccounts_PropagatesFetchError(t *testing.T) {
	// Arrange
	mock := &mockServiceAccountServer{
		listServiceAccounts: func(context.Context, *iamv1.ListServiceAccountsRequest) (*iamv1.ListServiceAccountsResponse, error) {
			return nil, status.Error(codes.Internal, "boom")
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	var gotErr error
	for _, err := range client.ListServiceAccounts(context.Background(), "p1") {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.Internal {
		t.Errorf("status.Code(err) = %v, want Internal", status.Code(gotErr))
	}
}

func TestDeleteServiceAccount_SendsServiceAccountIDAndPropagatesError(t *testing.T) {
	// Arrange
	var gotReq *iamv1.DeleteServiceAccountRequest
	mock := &mockServiceAccountServer{
		deleteServiceAccount: func(_ context.Context, req *iamv1.DeleteServiceAccountRequest) (*iamv1.DeleteServiceAccountResponse, error) {
			gotReq = req
			return nil, status.Error(codes.PermissionDenied, "no access")
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	err := client.DeleteServiceAccount(context.Background(), "sa1")

	// Assert
	if gotReq.ServiceAccountId != "sa1" {
		t.Errorf("server received ServiceAccountId = %q, want %q", gotReq.ServiceAccountId, "sa1")
	}
	if status.Code(err) != codes.PermissionDenied {
		t.Errorf("status.Code(err) = %v, want PermissionDenied", status.Code(err))
	}
}

func TestRotateServiceAccountKey_ReturnsNewSecret(t *testing.T) {
	// Arrange
	var gotReq *iamv1.RotateServiceAccountKeyRequest
	mock := &mockServiceAccountServer{
		rotateKey: func(_ context.Context, req *iamv1.RotateServiceAccountKeyRequest) (*iamv1.RotateServiceAccountKeyResponse, error) {
			gotReq = req
			return &iamv1.RotateServiceAccountKeyResponse{ClientId: "client-1", ClientSecret: "new-secret"}, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	got, err := client.RotateServiceAccountKey(context.Background(), "sa1")

	// Assert
	if err != nil {
		t.Fatalf("RotateServiceAccountKey: %v", err)
	}
	if gotReq.ServiceAccountId != "sa1" {
		t.Errorf("server received ServiceAccountId = %q, want %q", gotReq.ServiceAccountId, "sa1")
	}
	if got.ClientSecret != "new-secret" {
		t.Errorf("RotateServiceAccountKey().ClientSecret = %q, want %q", got.ClientSecret, "new-secret")
	}
}
