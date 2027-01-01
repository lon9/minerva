package organizationplatform_test

import (
	"context"
	"testing"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

type mockServer struct {
	organizationv1.UnimplementedOrganizationPlatformAdminServiceServer
	checkMembership func(*organizationv1.CheckMembershipRequest) (*organizationv1.CheckMembershipResponse, error)
	listOrgs        func(*organizationv1.ListOrganizationIDsForPrincipalRequest) (*organizationv1.ListOrganizationIDsForPrincipalResponse, error)
	listMembers     func(*organizationv1.ListMemberPrincipalIDsRequest) (*organizationv1.ListMemberPrincipalIDsResponse, error)
	ensure          func(*organizationv1.EnsurePlatformOrganizationMembershipRequest) (*organizationv1.EnsurePlatformOrganizationMembershipResponse, error)
}

func (m *mockServer) CheckMembership(_ context.Context, r *organizationv1.CheckMembershipRequest) (*organizationv1.CheckMembershipResponse, error) {
	return m.checkMembership(r)
}
func (m *mockServer) ListOrganizationIDsForPrincipal(_ context.Context, r *organizationv1.ListOrganizationIDsForPrincipalRequest) (*organizationv1.ListOrganizationIDsForPrincipalResponse, error) {
	return m.listOrgs(r)
}
func (m *mockServer) ListMemberPrincipalIDs(_ context.Context, r *organizationv1.ListMemberPrincipalIDsRequest) (*organizationv1.ListMemberPrincipalIDsResponse, error) {
	return m.listMembers(r)
}
func (m *mockServer) EnsurePlatformOrganizationMembership(_ context.Context, r *organizationv1.EnsurePlatformOrganizationMembershipRequest) (*organizationv1.EnsurePlatformOrganizationMembershipResponse, error) {
	return m.ensure(r)
}

func TestCheckMembership_SendsOrgAndPrincipalAndReturnsFlag(t *testing.T) {
	// Arrange
	var got *organizationv1.CheckMembershipRequest
	client := newTestClient(t, &mockServer{
		checkMembership: func(r *organizationv1.CheckMembershipRequest) (*organizationv1.CheckMembershipResponse, error) {
			got = r
			return &organizationv1.CheckMembershipResponse{IsMember: true, Role: "owner"}, nil
		},
	})

	// Act
	isMember, role, err := client.CheckMembership(context.Background(), "org-1", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("CheckMembership: %v", err)
	}
	if got.GetOrganizationId() != "org-1" || got.GetPrincipalId() != "user-1" {
		t.Fatalf("request = %v", got)
	}
	if !isMember || role != "owner" {
		t.Fatalf("(isMember, role) = (%v, %q), want (true, owner)", isMember, role)
	}
}

func TestListOrganizationIDsForPrincipal_ReturnsIDs(t *testing.T) {
	// Arrange
	var got *organizationv1.ListOrganizationIDsForPrincipalRequest
	client := newTestClient(t, &mockServer{
		listOrgs: func(r *organizationv1.ListOrganizationIDsForPrincipalRequest) (*organizationv1.ListOrganizationIDsForPrincipalResponse, error) {
			got = r
			return &organizationv1.ListOrganizationIDsForPrincipalResponse{OrganizationIds: []string{"org-1", "org-2"}}, nil
		},
	})

	// Act
	ids, err := client.ListOrganizationIDsForPrincipal(context.Background(), "user-1")

	// Assert
	if err != nil {
		t.Fatalf("ListOrganizationIDsForPrincipal: %v", err)
	}
	if got.GetPrincipalId() != "user-1" {
		t.Fatalf("principal_id = %q", got.GetPrincipalId())
	}
	if len(ids) != 2 || ids[1] != "org-2" {
		t.Fatalf("ids = %v", ids)
	}
}

func TestListMemberPrincipalIDs_FollowsPageTokens(t *testing.T) {
	// Arrange
	var seen []*organizationv1.ListMemberPrincipalIDsRequest
	client := newTestClient(t, &mockServer{
		listMembers: func(r *organizationv1.ListMemberPrincipalIDsRequest) (*organizationv1.ListMemberPrincipalIDsResponse, error) {
			seen = append(seen, r)
			if r.GetPageToken() == "" {
				return &organizationv1.ListMemberPrincipalIDsResponse{PrincipalIds: []string{"u1"}, NextPageToken: "p2"}, nil
			}
			return &organizationv1.ListMemberPrincipalIDsResponse{PrincipalIds: []string{"u2"}}, nil
		},
	})

	// Act
	var ids []string
	for id, err := range client.ListMemberPrincipalIDs(context.Background(), "org-1") {
		if err != nil {
			t.Fatalf("ListMemberPrincipalIDs: %v", err)
		}
		ids = append(ids, id)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "u1" || ids[1] != "u2" {
		t.Fatalf("ids = %v, want [u1 u2]", ids)
	}
	if len(seen) != 2 || seen[0].GetOrganizationId() != "org-1" {
		t.Fatalf("requests = %v", seen)
	}
}

func TestEnsurePlatformOrganizationMembership_SendsPrincipal(t *testing.T) {
	// Arrange
	var got *organizationv1.EnsurePlatformOrganizationMembershipRequest
	client := newTestClient(t, &mockServer{
		ensure: func(r *organizationv1.EnsurePlatformOrganizationMembershipRequest) (*organizationv1.EnsurePlatformOrganizationMembershipResponse, error) {
			got = r
			return &organizationv1.EnsurePlatformOrganizationMembershipResponse{}, nil
		},
	})

	// Act
	err := client.EnsurePlatformOrganizationMembership(context.Background(), "user-1")

	// Assert
	if err != nil {
		t.Fatalf("EnsurePlatformOrganizationMembership: %v", err)
	}
	if got.GetPrincipalId() != "user-1" {
		t.Fatalf("principal_id = %q", got.GetPrincipalId())
	}
}
