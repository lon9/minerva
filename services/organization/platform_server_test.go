package organization

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/organizationrepo"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/rbac"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/proto/paas/organization/v1/organizationv1connect"
)

// fakePlatformMemberRepo records the last call this test made and returns
// the response/error it was told to, standing in for
// *organizationrepo.MemberRepository's IsMember/ListOrganizationIDsForPrincipal.
type fakePlatformMemberRepo struct {
	getMemberOrganizationID string
	getMemberPrincipalID    string
	getMemberResult         organizationrepo.Member
	getMemberErr            error

	listPrincipalID string
	listIDs         []string
	listErr         error

	listMembersOrganizationID string
	listMembersPageSize       int
	listMembersPageToken      string
	listMembersResult         []organizationrepo.Member
	listMembersNextPageToken  string
	listMembersErr            error

	ensureMemberOrganizationID string
	ensureMemberPrincipalID    string
	ensureMemberRole           string
	ensureMemberErr            error
}

func (f *fakePlatformMemberRepo) GetMember(_ context.Context, organizationID, principalID string) (organizationrepo.Member, error) {
	f.getMemberOrganizationID = organizationID
	f.getMemberPrincipalID = principalID
	return f.getMemberResult, f.getMemberErr
}

func (f *fakePlatformMemberRepo) ListOrganizationIDsForPrincipal(_ context.Context, principalID string) ([]string, error) {
	f.listPrincipalID = principalID
	return f.listIDs, f.listErr
}

func (f *fakePlatformMemberRepo) ListMembers(_ context.Context, organizationID string, pageSize int, pageToken string) ([]organizationrepo.Member, string, error) {
	f.listMembersOrganizationID = organizationID
	f.listMembersPageSize = pageSize
	f.listMembersPageToken = pageToken
	return f.listMembersResult, f.listMembersNextPageToken, f.listMembersErr
}

func (f *fakePlatformMemberRepo) EnsureMember(_ context.Context, organizationID, principalID, role string) error {
	f.ensureMemberOrganizationID = organizationID
	f.ensureMemberPrincipalID = principalID
	f.ensureMemberRole = role
	return f.ensureMemberErr
}

// trustedSystemServiceContext returns a context carrying the Caller
// NewPlatformAuthInterceptor would attach for Project Service's own trusted
// ServiceAccount (ADR-0049's claim-based Caller判定), mirroring
// services/notification/service_operator_server_test.go's helper of the same
// shape.
func trustedSystemServiceContext() context.Context {
	return withCaller(context.Background(), caller.Caller{
		Principal:              rbac.Principal{ID: "project-service-sa", Type: rbac.PrincipalServiceAccount},
		IsTrustedSystemService: true,
	})
}

// untrustedCallerContext returns a context carrying an authenticated Caller
// that is not a trusted system service (a plain user), for the "wrong
// caller type" rejection tests below.
func untrustedCallerContext() context.Context {
	return withCaller(context.Background(), caller.Caller{
		Principal: rbac.Principal{ID: "user-1", Type: rbac.PrincipalUser},
	})
}

func TestPlatformServer_ImplementsTheOrganizationPlatformAdminServiceHandler(t *testing.T) {
	var _ organizationv1connect.OrganizationPlatformAdminServiceHandler = NewPlatformServer(&fakePlatformMemberRepo{})
}

func TestCheckMembership_ReturnsIsMemberFromTheRepository(t *testing.T) {
	// Arrange
	members := &fakePlatformMemberRepo{getMemberResult: organizationrepo.Member{Role: "owner"}}
	server := NewPlatformServer(members)
	req := &organizationv1.CheckMembershipRequest{OrganizationId: "org-1", PrincipalId: "user-1"}

	// Act
	resp, err := server.CheckMembership(connecttest.WithRequest(t, trustedSystemServiceContext(), req))

	// Assert
	if err != nil {
		t.Fatalf("CheckMembership: %v", err)
	}
	if !resp.GetIsMember() {
		t.Fatalf("CheckMembership is_member = false, want true")
	}
	if got := resp.GetRole(); got != "owner" {
		t.Fatalf("CheckMembership role = %q, want owner", got)
	}
	if members.getMemberOrganizationID != "org-1" || members.getMemberPrincipalID != "user-1" {
		t.Fatalf("GetMember called with (%q, %q), want (org-1, user-1)", members.getMemberOrganizationID, members.getMemberPrincipalID)
	}
}

func TestCheckMembership_ReturnsMemberRoleForANonOwnerMember(t *testing.T) {
	// Arrange
	server := NewPlatformServer(&fakePlatformMemberRepo{getMemberResult: organizationrepo.Member{Role: "member"}})
	req := &organizationv1.CheckMembershipRequest{OrganizationId: "org-1", PrincipalId: "user-1"}

	// Act
	resp, err := server.CheckMembership(connecttest.WithRequest(t, trustedSystemServiceContext(), req))

	// Assert
	if err != nil {
		t.Fatalf("CheckMembership: %v", err)
	}
	if !resp.GetIsMember() || resp.GetRole() != "member" {
		t.Fatalf("CheckMembership = (is_member %v, role %q), want (true, member)", resp.GetIsMember(), resp.GetRole())
	}
}

func TestCheckMembership_ReturnsNotMemberWithEmptyRoleWhenThePrincipalIsNotInTheOrganization(t *testing.T) {
	// Arrange
	server := NewPlatformServer(&fakePlatformMemberRepo{getMemberErr: organizationrepo.ErrNotFound})
	req := &organizationv1.CheckMembershipRequest{OrganizationId: "org-1", PrincipalId: "stranger"}

	// Act
	resp, err := server.CheckMembership(connecttest.WithRequest(t, trustedSystemServiceContext(), req))

	// Assert
	if err != nil {
		t.Fatalf("CheckMembership: %v", err)
	}
	if resp.GetIsMember() || resp.GetRole() != "" {
		t.Fatalf("CheckMembership = (is_member %v, role %q), want (false, empty)", resp.GetIsMember(), resp.GetRole())
	}
}

func TestCheckMembership_RejectsACallerThatIsNotATrustedSystemService(t *testing.T) {
	// Arrange
	server := NewPlatformServer(&fakePlatformMemberRepo{getMemberResult: organizationrepo.Member{Role: "member"}})
	req := &organizationv1.CheckMembershipRequest{OrganizationId: "org-1", PrincipalId: "user-1"}

	// Act
	_, err := server.CheckMembership(connecttest.WithRequest(t, untrustedCallerContext(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("CheckMembership code = %v, want CodePermissionDenied", connect.CodeOf(err))
	}
}

func TestCheckMembership_RejectsWhenNoAuthenticatedCallerIsInContext(t *testing.T) {
	// Arrange
	server := NewPlatformServer(&fakePlatformMemberRepo{getMemberResult: organizationrepo.Member{Role: "member"}})
	req := &organizationv1.CheckMembershipRequest{OrganizationId: "org-1", PrincipalId: "user-1"}

	// Act
	_, err := server.CheckMembership(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("CheckMembership code = %v, want CodeUnauthenticated", connect.CodeOf(err))
	}
}

func TestCheckMembership_WrapsARepositoryErrorAsInternal(t *testing.T) {
	// Arrange
	members := &fakePlatformMemberRepo{getMemberErr: errors.New("boom")}
	server := NewPlatformServer(members)
	req := &organizationv1.CheckMembershipRequest{OrganizationId: "org-1", PrincipalId: "user-1"}

	// Act
	_, err := server.CheckMembership(connecttest.WithRequest(t, trustedSystemServiceContext(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("CheckMembership code = %v, want CodeInternal", connect.CodeOf(err))
	}
}

func TestListOrganizationIDsForPrincipal_ReturnsTheIDsFromTheRepository(t *testing.T) {
	// Arrange
	members := &fakePlatformMemberRepo{listIDs: []string{"org-1", "org-2"}}
	server := NewPlatformServer(members)
	req := &organizationv1.ListOrganizationIDsForPrincipalRequest{PrincipalId: "user-1"}

	// Act
	resp, err := server.ListOrganizationIDsForPrincipal(connecttest.WithRequest(t, trustedSystemServiceContext(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListOrganizationIDsForPrincipal: %v", err)
	}
	if got := resp.GetOrganizationIds(); len(got) != 2 || got[0] != "org-1" || got[1] != "org-2" {
		t.Fatalf("organization_ids = %v, want [org-1 org-2]", got)
	}
	if members.listPrincipalID != "user-1" {
		t.Fatalf("ListOrganizationIDsForPrincipal called with %q, want user-1", members.listPrincipalID)
	}
}

func TestListOrganizationIDsForPrincipal_RejectsACallerThatIsNotATrustedSystemService(t *testing.T) {
	// Arrange
	server := NewPlatformServer(&fakePlatformMemberRepo{listIDs: []string{"org-1"}})
	req := &organizationv1.ListOrganizationIDsForPrincipalRequest{PrincipalId: "user-1"}

	// Act
	_, err := server.ListOrganizationIDsForPrincipal(connecttest.WithRequest(t, untrustedCallerContext(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("ListOrganizationIDsForPrincipal code = %v, want CodePermissionDenied", connect.CodeOf(err))
	}
}

func TestListOrganizationIDsForPrincipal_RejectsWhenNoAuthenticatedCallerIsInContext(t *testing.T) {
	// Arrange
	server := NewPlatformServer(&fakePlatformMemberRepo{listIDs: []string{"org-1"}})
	req := &organizationv1.ListOrganizationIDsForPrincipalRequest{PrincipalId: "user-1"}

	// Act
	_, err := server.ListOrganizationIDsForPrincipal(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("ListOrganizationIDsForPrincipal code = %v, want CodeUnauthenticated", connect.CodeOf(err))
	}
}

func TestListOrganizationIDsForPrincipal_WrapsARepositoryErrorAsInternal(t *testing.T) {
	// Arrange
	members := &fakePlatformMemberRepo{listErr: errors.New("boom")}
	server := NewPlatformServer(members)
	req := &organizationv1.ListOrganizationIDsForPrincipalRequest{PrincipalId: "user-1"}

	// Act
	_, err := server.ListOrganizationIDsForPrincipal(connecttest.WithRequest(t, trustedSystemServiceContext(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("ListOrganizationIDsForPrincipal code = %v, want CodeInternal", connect.CodeOf(err))
	}
}

func TestEnsurePlatformOrganizationMembership_AddsTheCallerSuppliedPrincipalAsOwnerOfTheFixedPlatformOrganization(t *testing.T) {
	// Arrange
	members := &fakePlatformMemberRepo{}
	server := NewPlatformServer(members)
	req := &organizationv1.EnsurePlatformOrganizationMembershipRequest{PrincipalId: "operator-1"}

	// Act
	_, err := server.EnsurePlatformOrganizationMembership(connecttest.WithRequest(t, trustedSystemServiceContext(), req))

	// Assert
	if err != nil {
		t.Fatalf("EnsurePlatformOrganizationMembership: %v", err)
	}
	if members.ensureMemberOrganizationID != PlatformOrganizationID {
		t.Fatalf("EnsureMember organization_id = %q, want %q", members.ensureMemberOrganizationID, PlatformOrganizationID)
	}
	if members.ensureMemberPrincipalID != "operator-1" {
		t.Fatalf("EnsureMember principal_id = %q, want operator-1", members.ensureMemberPrincipalID)
	}
	if members.ensureMemberRole != "owner" {
		t.Fatalf("EnsureMember role = %q, want owner", members.ensureMemberRole)
	}
}

func TestEnsurePlatformOrganizationMembership_RejectsACallerThatIsNotATrustedSystemService(t *testing.T) {
	// Arrange
	server := NewPlatformServer(&fakePlatformMemberRepo{})
	req := &organizationv1.EnsurePlatformOrganizationMembershipRequest{PrincipalId: "operator-1"}

	// Act
	_, err := server.EnsurePlatformOrganizationMembership(connecttest.WithRequest(t, untrustedCallerContext(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("EnsurePlatformOrganizationMembership code = %v, want CodePermissionDenied", connect.CodeOf(err))
	}
}

func TestEnsurePlatformOrganizationMembership_RejectsWhenNoAuthenticatedCallerIsInContext(t *testing.T) {
	// Arrange
	server := NewPlatformServer(&fakePlatformMemberRepo{})
	req := &organizationv1.EnsurePlatformOrganizationMembershipRequest{PrincipalId: "operator-1"}

	// Act
	_, err := server.EnsurePlatformOrganizationMembership(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("EnsurePlatformOrganizationMembership code = %v, want CodeUnauthenticated", connect.CodeOf(err))
	}
}

func TestEnsurePlatformOrganizationMembership_WrapsARepositoryErrorAsInternal(t *testing.T) {
	// Arrange
	members := &fakePlatformMemberRepo{ensureMemberErr: errors.New("boom")}
	server := NewPlatformServer(members)
	req := &organizationv1.EnsurePlatformOrganizationMembershipRequest{PrincipalId: "operator-1"}

	// Act
	_, err := server.EnsurePlatformOrganizationMembership(connecttest.WithRequest(t, trustedSystemServiceContext(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("EnsurePlatformOrganizationMembership code = %v, want CodeInternal", connect.CodeOf(err))
	}
}

func TestListMemberPrincipalIDs_ReturnsTheOrganizationsMemberIDsAndNextPageToken(t *testing.T) {
	// Arrange
	members := &fakePlatformMemberRepo{
		listMembersResult: []organizationrepo.Member{
			{OrganizationID: "org-1", PrincipalID: "user-1", Role: "owner"},
			{OrganizationID: "org-1", PrincipalID: "user-2", Role: "member"},
		},
		listMembersNextPageToken: "user-2",
	}
	server := NewPlatformServer(members)
	req := &organizationv1.ListMemberPrincipalIDsRequest{OrganizationId: "org-1", PageSize: 2, PageToken: "user-0"}

	// Act
	resp, err := server.ListMemberPrincipalIDs(connecttest.WithRequest(t, trustedSystemServiceContext(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListMemberPrincipalIDs: %v", err)
	}
	if got := resp.GetPrincipalIds(); len(got) != 2 || got[0] != "user-1" || got[1] != "user-2" {
		t.Fatalf("principal_ids = %v, want [user-1 user-2]", got)
	}
	if resp.GetNextPageToken() != "user-2" {
		t.Fatalf("next_page_token = %q, want user-2", resp.GetNextPageToken())
	}
	if members.listMembersOrganizationID != "org-1" || members.listMembersPageSize != 2 || members.listMembersPageToken != "user-0" {
		t.Fatalf("ListMembers called with (%q, %d, %q), want (org-1, 2, user-0)", members.listMembersOrganizationID, members.listMembersPageSize, members.listMembersPageToken)
	}
}

func TestListMemberPrincipalIDs_FallsBackToTheDefaultPageSizeWhenUnset(t *testing.T) {
	// Arrange
	members := &fakePlatformMemberRepo{}
	server := NewPlatformServer(members)
	req := &organizationv1.ListMemberPrincipalIDsRequest{OrganizationId: "org-1"}

	// Act
	_, err := server.ListMemberPrincipalIDs(connecttest.WithRequest(t, trustedSystemServiceContext(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListMemberPrincipalIDs: %v", err)
	}
	if members.listMembersPageSize != defaultPageSize {
		t.Fatalf("page size = %d, want %d", members.listMembersPageSize, defaultPageSize)
	}
}

func TestListMemberPrincipalIDs_RejectsACallerThatIsNotATrustedSystemService(t *testing.T) {
	// Arrange
	server := NewPlatformServer(&fakePlatformMemberRepo{})
	req := &organizationv1.ListMemberPrincipalIDsRequest{OrganizationId: "org-1"}

	// Act
	_, err := server.ListMemberPrincipalIDs(connecttest.WithRequest(t, untrustedCallerContext(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v, want CodePermissionDenied", connect.CodeOf(err))
	}
}

func TestListMemberPrincipalIDs_RejectsWhenNoAuthenticatedCallerIsInContext(t *testing.T) {
	// Arrange
	server := NewPlatformServer(&fakePlatformMemberRepo{})
	req := &organizationv1.ListMemberPrincipalIDsRequest{OrganizationId: "org-1"}

	// Act
	_, err := server.ListMemberPrincipalIDs(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("code = %v, want CodeUnauthenticated", connect.CodeOf(err))
	}
}

func TestListMemberPrincipalIDs_WrapsARepositoryErrorAsInternal(t *testing.T) {
	// Arrange
	server := NewPlatformServer(&fakePlatformMemberRepo{listMembersErr: errors.New("boom")})
	req := &organizationv1.ListMemberPrincipalIDsRequest{OrganizationId: "org-1"}

	// Act
	_, err := server.ListMemberPrincipalIDs(connecttest.WithRequest(t, trustedSystemServiceContext(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want CodeInternal", connect.CodeOf(err))
	}
}
