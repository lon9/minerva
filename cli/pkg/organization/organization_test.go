package organization_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

type fakeOrganizationServer struct {
	organizationv1.UnimplementedOrganizationServiceServer

	created *organizationv1.Organization
	org     *organizationv1.Organization
	getErr  error
}

func (f *fakeOrganizationServer) CreateOrganization(ctx context.Context, req *organizationv1.CreateOrganizationRequest) (*organizationv1.Organization, error) {
	f.created = &organizationv1.Organization{OrganizationId: "org-1", Name: req.Name}
	return f.created, nil
}

func (f *fakeOrganizationServer) GetOrganization(ctx context.Context, req *organizationv1.GetOrganizationRequest) (*organizationv1.Organization, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.org, nil
}

func (f *fakeOrganizationServer) ListOrganizations(ctx context.Context, req *organizationv1.ListOrganizationsRequest) (*organizationv1.ListOrganizationsResponse, error) {
	return &organizationv1.ListOrganizationsResponse{Organizations: []*organizationv1.Organization{{OrganizationId: "org-1", Name: "acme"}}}, nil
}

func TestOrganizationsCreate_CreatesOrganization(t *testing.T) {
	// Arrange
	fake := &fakeOrganizationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execOrganizationCommand(t, f, stdout, "organizations", "create", "--name", "acme")

	// Assert
	if err != nil {
		t.Fatalf("execOrganizationCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.Name != "acme" {
		t.Errorf("CreateOrganization got %+v, want name acme", fake.created)
	}
	if !strings.Contains(stdout.String(), "org-1") {
		t.Errorf("output = %q, want the new organization's id", stdout.String())
	}
}

func TestOrganizationsGet_PrintsOrganization(t *testing.T) {
	// Arrange
	fake := &fakeOrganizationServer{org: &organizationv1.Organization{OrganizationId: "org-1", Name: "acme"}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execOrganizationCommand(t, f, stdout, "organizations", "get", "org-1")

	// Assert
	if err != nil {
		t.Fatalf("execOrganizationCommand: %v", err)
	}
	if !strings.Contains(stdout.String(), "acme") {
		t.Errorf("output = %q, want the organization's name", stdout.String())
	}
}

func TestOrganizationsGet_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeOrganizationServer{getErr: status.Error(codes.NotFound, "no such organization")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execOrganizationCommand(t, f, stdout, "organizations", "get", "missing")

	// Assert
	if err == nil {
		t.Fatal("execOrganizationCommand(get, not found): want error, got nil")
	}
}

func TestOrganizationsList_RendersResults(t *testing.T) {
	// Arrange
	fake := &fakeOrganizationServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execOrganizationCommand(t, f, stdout, "organizations", "list")

	// Assert
	if err != nil {
		t.Fatalf("execOrganizationCommand: %v", err)
	}
	if !strings.Contains(stdout.String(), "acme") {
		t.Errorf("output = %q, want the organization listed", stdout.String())
	}
}
