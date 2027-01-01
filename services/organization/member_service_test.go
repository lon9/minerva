package organization_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/organizationrepo"
	"github.com/lon9/minerva/services/organization"
)

// fakeMemberRepoForMemberService is an in-memory double for the subset of
// *organizationrepo.MemberRepository *organization.MemberService needs.
type fakeMemberRepoForMemberService struct {
	getMemberResult         organizationrepo.Member
	getMemberErr            error
	gotGetMemberOrgID       string
	gotGetMemberPrincipalID string

	addMemberResult                            organizationrepo.Member
	addMemberErr                               error
	gotAddOrgID, gotAddPrincipalID, gotAddRole string
	addMemberCalls                             int

	removeMemberErr                      error
	gotRemoveOrgID, gotRemovePrincipalID string
	removeMemberCalls                    int

	listMembersResult    []organizationrepo.Member
	listMembersNextToken string
	listMembersErr       error
	gotListOrgID         string
	gotListPageSize      int
	gotListPageToken     string
}

func (f *fakeMemberRepoForMemberService) GetMember(_ context.Context, organizationID, principalID string) (organizationrepo.Member, error) {
	f.gotGetMemberOrgID, f.gotGetMemberPrincipalID = organizationID, principalID
	if f.getMemberErr != nil {
		return organizationrepo.Member{}, f.getMemberErr
	}
	return f.getMemberResult, nil
}

func (f *fakeMemberRepoForMemberService) AddMember(_ context.Context, organizationID, principalID, role string) (organizationrepo.Member, error) {
	f.addMemberCalls++
	f.gotAddOrgID, f.gotAddPrincipalID, f.gotAddRole = organizationID, principalID, role
	if f.addMemberErr != nil {
		return organizationrepo.Member{}, f.addMemberErr
	}
	return f.addMemberResult, nil
}

func (f *fakeMemberRepoForMemberService) RemoveMember(_ context.Context, organizationID, principalID string) error {
	f.removeMemberCalls++
	f.gotRemoveOrgID, f.gotRemovePrincipalID = organizationID, principalID
	return f.removeMemberErr
}

func (f *fakeMemberRepoForMemberService) ListMembers(_ context.Context, organizationID string, pageSize int, pageToken string) ([]organizationrepo.Member, string, error) {
	f.gotListOrgID, f.gotListPageSize, f.gotListPageToken = organizationID, pageSize, pageToken
	if f.listMembersErr != nil {
		return nil, "", f.listMembersErr
	}
	return f.listMembersResult, f.listMembersNextToken, nil
}

const (
	testOrgID    = "org-1"
	testOwnerID  = "owner-1"
	testMemberID = "member-1"
)

func ownerMember(orgID, principalID string) organizationrepo.Member {
	return organizationrepo.Member{OrganizationID: orgID, PrincipalID: principalID, Role: "owner"}
}

func plainMember(orgID, principalID string) organizationrepo.Member {
	return organizationrepo.Member{OrganizationID: orgID, PrincipalID: principalID, Role: "member"}
}

func TestMemberService_AddMember_AddsMemberWhenCallerIsOwner(t *testing.T) {
	// Arrange
	members := &fakeMemberRepoForMemberService{
		getMemberResult: ownerMember(testOrgID, testOwnerID),
		addMemberResult: plainMember(testOrgID, "new-member"),
	}
	svc := organization.NewMemberService(members)

	// Act
	got, err := svc.AddMember(context.Background(), testOrgID, testOwnerID, "new-member", "member")

	// Assert
	if err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	if got != members.addMemberResult {
		t.Fatalf("got %+v, want %+v", got, members.addMemberResult)
	}
	if members.gotAddOrgID != testOrgID || members.gotAddPrincipalID != "new-member" || members.gotAddRole != "member" {
		t.Fatalf("AddMember called with org=%q principal=%q role=%q", members.gotAddOrgID, members.gotAddPrincipalID, members.gotAddRole)
	}
}

func TestMemberService_AddMember_ReturnsErrNotOwnerWhenCallerIsAPlainMember(t *testing.T) {
	// Arrange: design doc 3.1節 - AddMember requires the caller to be an
	// owner, not merely a member.
	members := &fakeMemberRepoForMemberService{getMemberResult: plainMember(testOrgID, testMemberID)}
	svc := organization.NewMemberService(members)

	// Act
	_, err := svc.AddMember(context.Background(), testOrgID, testMemberID, "new-member", "member")

	// Assert
	if !errors.Is(err, organization.ErrNotOwner) {
		t.Fatalf("got err %v, want ErrNotOwner", err)
	}
	if members.addMemberCalls != 0 {
		t.Fatalf("expected AddMember not to be called, but it was called %d times", members.addMemberCalls)
	}
}

func TestMemberService_AddMember_ReturnsErrNotMemberWhenCallerDoesNotBelong(t *testing.T) {
	// Arrange
	members := &fakeMemberRepoForMemberService{getMemberErr: organizationrepo.ErrNotFound}
	svc := organization.NewMemberService(members)

	// Act
	_, err := svc.AddMember(context.Background(), testOrgID, "stranger", "new-member", "member")

	// Assert
	if !errors.Is(err, organization.ErrNotMember) {
		t.Fatalf("got err %v, want ErrNotMember", err)
	}
	if members.addMemberCalls != 0 {
		t.Fatalf("expected AddMember not to be called, but it was called %d times", members.addMemberCalls)
	}
}

func TestMemberService_RemoveMember_RemovesMemberWhenCallerIsOwner(t *testing.T) {
	// Arrange
	members := &fakeMemberRepoForMemberService{getMemberResult: ownerMember(testOrgID, testOwnerID)}
	svc := organization.NewMemberService(members)

	// Act
	err := svc.RemoveMember(context.Background(), testOrgID, testOwnerID, testMemberID)

	// Assert
	if err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if members.gotRemoveOrgID != testOrgID || members.gotRemovePrincipalID != testMemberID {
		t.Fatalf("RemoveMember called with org=%q principal=%q, want %s/%s", members.gotRemoveOrgID, members.gotRemovePrincipalID, testOrgID, testMemberID)
	}
}

func TestMemberService_RemoveMember_ReturnsErrNotOwnerWhenCallerIsAPlainMember(t *testing.T) {
	// Arrange
	members := &fakeMemberRepoForMemberService{getMemberResult: plainMember(testOrgID, testMemberID)}
	svc := organization.NewMemberService(members)

	// Act
	err := svc.RemoveMember(context.Background(), testOrgID, testMemberID, "someone-else")

	// Assert
	if !errors.Is(err, organization.ErrNotOwner) {
		t.Fatalf("got err %v, want ErrNotOwner", err)
	}
	if members.removeMemberCalls != 0 {
		t.Fatalf("expected RemoveMember not to be called, but it was called %d times", members.removeMemberCalls)
	}
}

func TestMemberService_RemoveMember_PropagatesErrLastOwnerFromRepository(t *testing.T) {
	// Arrange: db/organizationrepo's RemoveMember already refuses to remove
	// an Organization's last owner (organizationrepo.ErrLastOwner) - the
	// Service layer must surface that as-is, not translate it away.
	members := &fakeMemberRepoForMemberService{
		getMemberResult: ownerMember(testOrgID, testOwnerID),
		removeMemberErr: organizationrepo.ErrLastOwner,
	}
	svc := organization.NewMemberService(members)

	// Act
	err := svc.RemoveMember(context.Background(), testOrgID, testOwnerID, testOwnerID)

	// Assert
	if !errors.Is(err, organizationrepo.ErrLastOwner) {
		t.Fatalf("got err %v, want ErrLastOwner", err)
	}
}

func TestMemberService_ListMembers_ReturnsMembersWhenCallerIsAMember(t *testing.T) {
	// Arrange: design doc 3.1節 - ListMembers only requires the caller to be
	// any member (owner or member), unlike AddMember/RemoveMember.
	members := &fakeMemberRepoForMemberService{
		getMemberResult:      plainMember(testOrgID, testMemberID),
		listMembersResult:    []organizationrepo.Member{ownerMember(testOrgID, testOwnerID)},
		listMembersNextToken: "next",
	}
	svc := organization.NewMemberService(members)

	// Act
	got, next, err := svc.ListMembers(context.Background(), testOrgID, testMemberID, 10, "")

	// Assert
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	if len(got) != 1 || got[0].PrincipalID != testOwnerID || next != "next" {
		t.Fatalf("got %+v/%q, want 1 member %s/next", got, next, testOwnerID)
	}
}

func TestMemberService_ListMembers_ReturnsErrNotMemberForNonMember(t *testing.T) {
	// Arrange
	members := &fakeMemberRepoForMemberService{getMemberErr: organizationrepo.ErrNotFound}
	svc := organization.NewMemberService(members)

	// Act
	_, _, err := svc.ListMembers(context.Background(), testOrgID, "stranger", 10, "")

	// Assert
	if !errors.Is(err, organization.ErrNotMember) {
		t.Fatalf("got err %v, want ErrNotMember", err)
	}
}

func TestMemberService_ListMembers_AppliesDefaultPageSizeWhenUnspecified(t *testing.T) {
	members := &fakeMemberRepoForMemberService{getMemberResult: plainMember(testOrgID, testMemberID)}
	svc := organization.NewMemberService(members)

	_, _, err := svc.ListMembers(context.Background(), testOrgID, testMemberID, 0, "")

	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	if members.gotListPageSize <= 0 {
		t.Fatalf("ListMembers called with pageSize=%d, want a positive default", members.gotListPageSize)
	}
}
