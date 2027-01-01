package organization_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

type mockOrganizationServer struct {
	organizationv1.UnimplementedOrganizationServiceServer
	createOrganization func(context.Context, *organizationv1.CreateOrganizationRequest) (*organizationv1.Organization, error)
	getOrganization    func(context.Context, *organizationv1.GetOrganizationRequest) (*organizationv1.Organization, error)
	listOrganizations  func(context.Context, *organizationv1.ListOrganizationsRequest) (*organizationv1.ListOrganizationsResponse, error)
}

func (m *mockOrganizationServer) CreateOrganization(ctx context.Context, req *organizationv1.CreateOrganizationRequest) (*organizationv1.Organization, error) {
	return m.createOrganization(ctx, req)
}

func (m *mockOrganizationServer) GetOrganization(ctx context.Context, req *organizationv1.GetOrganizationRequest) (*organizationv1.Organization, error) {
	return m.getOrganization(ctx, req)
}

func (m *mockOrganizationServer) ListOrganizations(ctx context.Context, req *organizationv1.ListOrganizationsRequest) (*organizationv1.ListOrganizationsResponse, error) {
	return m.listOrganizations(ctx, req)
}

func TestCreateOrganization_SendsNameAndReturnsOrganization(t *testing.T) {
	// Arrange
	var gotReq *organizationv1.CreateOrganizationRequest
	mock := &mockOrganizationServer{
		createOrganization: func(_ context.Context, req *organizationv1.CreateOrganizationRequest) (*organizationv1.Organization, error) {
			gotReq = req
			return &organizationv1.Organization{OrganizationId: "org-1", Name: req.Name}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	org, err := client.CreateOrganization(context.Background(), "acme")

	// Assert
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	if gotReq.Name != "acme" {
		t.Errorf("Name = %q, want acme", gotReq.Name)
	}
	if org.OrganizationId != "org-1" {
		t.Errorf("org.Id = %q, want org-1", org.OrganizationId)
	}
}

func TestCreateOrganization_ReturnsError(t *testing.T) {
	// Arrange
	wantErr := status.Error(codes.Internal, "boom")
	mock := &mockOrganizationServer{
		createOrganization: func(context.Context, *organizationv1.CreateOrganizationRequest) (*organizationv1.Organization, error) {
			return nil, wantErr
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.CreateOrganization(context.Background(), "acme")

	// Assert
	if status.Code(err) != codes.Internal {
		t.Errorf("err = %v, want Internal", err)
	}
}

func TestGetOrganization_SendsOrganizationID(t *testing.T) {
	// Arrange
	var gotReq *organizationv1.GetOrganizationRequest
	mock := &mockOrganizationServer{
		getOrganization: func(_ context.Context, req *organizationv1.GetOrganizationRequest) (*organizationv1.Organization, error) {
			gotReq = req
			return &organizationv1.Organization{OrganizationId: req.OrganizationId}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	org, err := client.GetOrganization(context.Background(), "org-1")

	// Assert
	if err != nil {
		t.Fatalf("GetOrganization: %v", err)
	}
	if gotReq.OrganizationId != "org-1" {
		t.Errorf("OrganizationId = %q, want org-1", gotReq.OrganizationId)
	}
	if org.OrganizationId != "org-1" {
		t.Errorf("org.Id = %q, want org-1", org.OrganizationId)
	}
}

func TestGetOrganization_ReturnsError(t *testing.T) {
	// Arrange
	wantErr := status.Error(codes.NotFound, "not found")
	mock := &mockOrganizationServer{
		getOrganization: func(context.Context, *organizationv1.GetOrganizationRequest) (*organizationv1.Organization, error) {
			return nil, wantErr
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.GetOrganization(context.Background(), "missing")

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Errorf("err = %v, want NotFound", err)
	}
}

func TestListOrganizations_IteratesAllPages(t *testing.T) {
	// Arrange
	pages := map[string]*organizationv1.ListOrganizationsResponse{
		"":     {Organizations: []*organizationv1.Organization{{OrganizationId: "org-1"}}, NextPageToken: "next"},
		"next": {Organizations: []*organizationv1.Organization{{OrganizationId: "org-2"}}, NextPageToken: ""},
	}
	mock := &mockOrganizationServer{
		listOrganizations: func(_ context.Context, req *organizationv1.ListOrganizationsRequest) (*organizationv1.ListOrganizationsResponse, error) {
			return pages[req.PageToken], nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var ids []string
	for org, err := range client.ListOrganizations(context.Background()) {
		if err != nil {
			t.Fatalf("ListOrganizations: %v", err)
		}
		ids = append(ids, org.OrganizationId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "org-1" || ids[1] != "org-2" {
		t.Fatalf("ids = %v, want [org-1 org-2]", ids)
	}
}

func TestListOrganizations_YieldsErrorOnFailure(t *testing.T) {
	// Arrange
	wantErr := status.Error(codes.Internal, "boom")
	mock := &mockOrganizationServer{
		listOrganizations: func(context.Context, *organizationv1.ListOrganizationsRequest) (*organizationv1.ListOrganizationsResponse, error) {
			return nil, wantErr
		},
	}
	client := newTestClient(t, mock)

	// Act
	var gotErr error
	for _, err := range client.ListOrganizations(context.Background()) {
		gotErr = err
	}

	// Assert
	if gotErr == nil || status.Code(gotErr) != codes.Internal {
		t.Errorf("gotErr = %v, want an Internal status error", gotErr)
	}
}
