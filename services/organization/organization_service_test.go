package organization_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/organizationrepo"
	"github.com/lon9/minerva/services/organization"
)

// fakeOrganizationRepo is an in-memory double for the subset of
// *organizationrepo.OrganizationRepository *organization.Service needs.
type fakeOrganizationRepo struct {
	createResult                      organizationrepo.Organization
	createErr                         error
	gotCreateName, gotCreateCreatedBy string

	getResult organizationrepo.Organization
	getErr    error
	gotGetID  string

	listByIDsResult    []organizationrepo.Organization
	listByIDsNextToken string
	listByIDsErr       error
	gotListByIDs       []string
	gotListPageSize    int
	gotListPageToken   string

	deleteErr   error
	gotDeleteID string
	deleteCalls int

	createdID string
}

func (f *fakeOrganizationRepo) Create(_ context.Context, name, createdBy string) (organizationrepo.Organization, error) {
	f.gotCreateName, f.gotCreateCreatedBy = name, createdBy
	if f.createErr != nil {
		return organizationrepo.Organization{}, f.createErr
	}
	return f.createResult, nil
}

func (f *fakeOrganizationRepo) CreateWithOwner(_ context.Context, id, name, createdBy string) (organizationrepo.Organization, error) {
	if f.createdID == id {
		return organizationrepo.Organization{}, organizationrepo.ErrOrganizationExists
	}
	f.createdID = id
	return organizationrepo.Organization{ID: id, Name: name, CreatedBy: createdBy}, nil
}

func (f *fakeOrganizationRepo) Get(_ context.Context, id string) (organizationrepo.Organization, error) {
	f.gotGetID = id
	if f.getErr != nil {
		return organizationrepo.Organization{}, f.getErr
	}
	return f.getResult, nil
}

func (f *fakeOrganizationRepo) ListByIDs(_ context.Context, ids []string, pageSize int, pageToken string) ([]organizationrepo.Organization, string, error) {
	f.gotListByIDs, f.gotListPageSize, f.gotListPageToken = ids, pageSize, pageToken
	if f.listByIDsErr != nil {
		return nil, "", f.listByIDsErr
	}
	return f.listByIDsResult, f.listByIDsNextToken, nil
}

func (f *fakeOrganizationRepo) Delete(_ context.Context, id string) error {
	f.deleteCalls++
	f.gotDeleteID = id
	return f.deleteErr
}

// fakeMemberRepoForOrgService is an in-memory double for the subset of
// *organizationrepo.MemberRepository *organization.Service needs.
type fakeMemberRepoForOrgService struct {
	addMemberResult                            organizationrepo.Member
	addMemberErr                               error
	gotAddOrgID, gotAddPrincipalID, gotAddRole string
	addMemberCalls                             int

	getMemberResult         organizationrepo.Member
	getMemberErr            error
	gotGetMemberOrgID       string
	gotGetMemberPrincipalID string

	listOrgIDsResult         []string
	listOrgIDsErr            error
	gotListOrgIDsPrincipalID string
}

func (f *fakeMemberRepoForOrgService) AddMember(_ context.Context, organizationID, principalID, role string) (organizationrepo.Member, error) {
	f.addMemberCalls++
	f.gotAddOrgID, f.gotAddPrincipalID, f.gotAddRole = organizationID, principalID, role
	if f.addMemberErr != nil {
		return organizationrepo.Member{}, f.addMemberErr
	}
	return f.addMemberResult, nil
}

func (f *fakeMemberRepoForOrgService) GetMember(_ context.Context, organizationID, principalID string) (organizationrepo.Member, error) {
	f.gotGetMemberOrgID, f.gotGetMemberPrincipalID = organizationID, principalID
	if f.getMemberErr != nil {
		return organizationrepo.Member{}, f.getMemberErr
	}
	return f.getMemberResult, nil
}

func (f *fakeMemberRepoForOrgService) ListOrganizationIDsForPrincipal(_ context.Context, principalID string) ([]string, error) {
	f.gotListOrgIDsPrincipalID = principalID
	if f.listOrgIDsErr != nil {
		return nil, f.listOrgIDsErr
	}
	return f.listOrgIDsResult, nil
}

func TestService_CreateOrganization_AddsCreatorAsOwnerAfterCreatingTheOrganizationRow(t *testing.T) {
	// Arrange
	orgs := &fakeOrganizationRepo{createResult: organizationrepo.Organization{ID: "org-1", Name: "acme", CreatedBy: "user-1"}}
	members := &fakeMemberRepoForOrgService{}
	svc := organization.NewService(orgs, members)

	// Act
	got, err := svc.CreateOrganization(context.Background(), "acme", "user-1", "")

	// Assert
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	if got != orgs.createResult {
		t.Fatalf("got %+v, want %+v", got, orgs.createResult)
	}
	if members.gotAddOrgID != "org-1" || members.gotAddPrincipalID != "user-1" || members.gotAddRole != "owner" {
		t.Fatalf("AddMember called with org=%q principal=%q role=%q, want org-1/user-1/owner", members.gotAddOrgID, members.gotAddPrincipalID, members.gotAddRole)
	}
	if orgs.deleteCalls != 0 {
		t.Fatalf("expected no compensating delete, but Delete was called %d times", orgs.deleteCalls)
	}
}

func TestService_CreateOrganization_PropagatesRepositoryErrorWithoutAddingOwner(t *testing.T) {
	// Arrange
	wantErr := errors.New("db unavailable")
	orgs := &fakeOrganizationRepo{createErr: wantErr}
	members := &fakeMemberRepoForOrgService{}
	svc := organization.NewService(orgs, members)

	// Act
	_, err := svc.CreateOrganization(context.Background(), "acme", "user-1", "")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
	if members.addMemberCalls != 0 {
		t.Fatalf("expected AddMember not to be called, but it was called %d times", members.addMemberCalls)
	}
}

func TestService_CreateOrganization_CompensatesByDeletingWhenAddMemberFails(t *testing.T) {
	// Arrange: design doc 3.1節 - a failed owner grant must not leave an
	// orphaned Organization with no owner behind.
	wantAddErr := errors.New("db unavailable")
	orgs := &fakeOrganizationRepo{createResult: organizationrepo.Organization{ID: "org-1"}}
	members := &fakeMemberRepoForOrgService{addMemberErr: wantAddErr}
	svc := organization.NewService(orgs, members)

	// Act
	_, err := svc.CreateOrganization(context.Background(), "acme", "user-1", "")

	// Assert
	if !errors.Is(err, wantAddErr) {
		t.Fatalf("got err %v, want it to wrap %v", err, wantAddErr)
	}
	if orgs.deleteCalls != 1 || orgs.gotDeleteID != "org-1" {
		t.Fatalf("expected compensating Delete(org-1) exactly once, got %d calls with id=%q", orgs.deleteCalls, orgs.gotDeleteID)
	}
}

func TestService_CreateOrganization_ReturnsCombinedErrorWhenCompensatingDeleteAlsoFails(t *testing.T) {
	// Arrange
	wantAddErr := errors.New("db unavailable")
	wantDeleteErr := errors.New("delete failed")
	orgs := &fakeOrganizationRepo{createResult: organizationrepo.Organization{ID: "org-1"}, deleteErr: wantDeleteErr}
	members := &fakeMemberRepoForOrgService{addMemberErr: wantAddErr}
	svc := organization.NewService(orgs, members)

	// Act
	_, err := svc.CreateOrganization(context.Background(), "acme", "user-1", "")

	// Assert
	if err == nil {
		t.Fatalf("expected an error")
	}
	if !errors.Is(err, wantAddErr) {
		t.Fatalf("got err %v, want it to wrap the add-member error %v", err, wantAddErr)
	}
	if !errors.Is(err, wantDeleteErr) {
		t.Fatalf("got err %v, want it to wrap the compensating delete error %v", err, wantDeleteErr)
	}
}

func TestService_GetOrganization_ReturnsOrganizationForMember(t *testing.T) {
	// Arrange
	orgs := &fakeOrganizationRepo{getResult: organizationrepo.Organization{ID: "org-1", Name: "acme"}}
	members := &fakeMemberRepoForOrgService{getMemberResult: organizationrepo.Member{OrganizationID: "org-1", PrincipalID: "user-1", Role: "member"}}
	svc := organization.NewService(orgs, members)

	// Act
	got, err := svc.GetOrganization(context.Background(), "org-1", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("GetOrganization: %v", err)
	}
	if got != orgs.getResult {
		t.Fatalf("got %+v, want %+v", got, orgs.getResult)
	}
	if members.gotGetMemberOrgID != "org-1" || members.gotGetMemberPrincipalID != "user-1" {
		t.Fatalf("GetMember called with org=%q principal=%q, want org-1/user-1", members.gotGetMemberOrgID, members.gotGetMemberPrincipalID)
	}
}

func TestService_GetOrganization_ReturnsErrNotMemberForNonMember(t *testing.T) {
	// Arrange: design doc 3.1節 - GetOrganization requires the caller to be a
	// member of the target Organization.
	orgs := &fakeOrganizationRepo{getResult: organizationrepo.Organization{ID: "org-1"}}
	members := &fakeMemberRepoForOrgService{getMemberErr: organizationrepo.ErrNotFound}
	svc := organization.NewService(orgs, members)

	// Act
	_, err := svc.GetOrganization(context.Background(), "org-1", "stranger")

	// Assert
	if !errors.Is(err, organization.ErrNotMember) {
		t.Fatalf("got err %v, want ErrNotMember", err)
	}
	if orgs.gotGetID != "" {
		t.Fatalf("expected the organization repository not to be queried for a non-member, but Get was called with %q", orgs.gotGetID)
	}
}

func TestService_ListOrganizations_ReturnsOnlyOrganizationsForCallersMembership(t *testing.T) {
	// Arrange: design doc 3.1節 - ListOrganizations returns only the
	// Organizations the caller belongs to, resolved via
	// ListOrganizationIDsForPrincipal then filtered through ListByIDs.
	orgs := &fakeOrganizationRepo{
		listByIDsResult:    []organizationrepo.Organization{{ID: "org-1"}},
		listByIDsNextToken: "next",
	}
	members := &fakeMemberRepoForOrgService{listOrgIDsResult: []string{"org-1"}}
	svc := organization.NewService(orgs, members)

	// Act
	got, next, err := svc.ListOrganizations(context.Background(), "user-1", 10, "")

	// Assert
	if err != nil {
		t.Fatalf("ListOrganizations: %v", err)
	}
	if members.gotListOrgIDsPrincipalID != "user-1" {
		t.Fatalf("ListOrganizationIDsForPrincipal called with %q, want user-1", members.gotListOrgIDsPrincipalID)
	}
	if len(orgs.gotListByIDs) != 1 || orgs.gotListByIDs[0] != "org-1" {
		t.Fatalf("ListByIDs called with %v, want [org-1]", orgs.gotListByIDs)
	}
	if len(got) != 1 || got[0].ID != "org-1" || next != "next" {
		t.Fatalf("got %+v/%q, want 1 organization org-1/next", got, next)
	}
}

func TestService_ListOrganizations_AppliesDefaultPageSizeWhenUnspecified(t *testing.T) {
	orgs := &fakeOrganizationRepo{}
	members := &fakeMemberRepoForOrgService{}
	svc := organization.NewService(orgs, members)

	_, _, err := svc.ListOrganizations(context.Background(), "user-1", 0, "")

	if err != nil {
		t.Fatalf("ListOrganizations: %v", err)
	}
	if orgs.gotListPageSize <= 0 {
		t.Fatalf("ListByIDs called with pageSize=%d, want a positive default", orgs.gotListPageSize)
	}
}

func TestService_ListOrganizations_ClampsExcessivePageSizeToServerMax(t *testing.T) {
	orgs := &fakeOrganizationRepo{}
	members := &fakeMemberRepoForOrgService{}
	svc := organization.NewService(orgs, members)

	_, _, err := svc.ListOrganizations(context.Background(), "user-1", 100000, "")

	if err != nil {
		t.Fatalf("ListOrganizations: %v", err)
	}
	if orgs.gotListPageSize <= 0 || orgs.gotListPageSize > 1000 {
		t.Fatalf("ListByIDs called with pageSize=%d, want a small clamped value, not the raw 100000", orgs.gotListPageSize)
	}
}

func TestService_CreateOrganization_ARetryWithTheSameRequestIDReturnsItOnlyToAMember(t *testing.T) {
	ctx := context.Background()
	orgs := &fakeOrganizationRepo{}
	members := &fakeMemberRepoForOrgService{}
	svc := organization.NewService(orgs, members)

	first, err := svc.CreateOrganization(ctx, "acme", "user-1", "retry-1")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	orgs.getResult = first
	again, err := svc.CreateOrganization(ctx, "acme", "user-1", "retry-1")
	if err != nil || again.ID != first.ID {
		t.Fatalf("retry = %+v, %v; want %s", again, err, first.ID)
	}

	// Excluded since: replaying the request must not give it back.
	members.getMemberErr = organizationrepo.ErrNotFound
	if _, err := svc.CreateOrganization(ctx, "acme", "user-1", "retry-1"); !errors.Is(err, organization.ErrNotMember) {
		t.Fatalf("err = %v, want ErrNotMember", err)
	}
}
