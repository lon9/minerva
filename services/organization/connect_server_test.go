package organization_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/organizationrepo"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/organization"
)

// fakeOrgService is an in-memory double for the subset of
// *organization.Service the Connect handler needs.
type fakeOrgService struct {
	err error

	createResult  organizationrepo.Organization
	gotCreateName string
	gotCreatedBy  string

	getResult    organizationrepo.Organization
	gotGetID     string
	gotGetCaller string

	listResult    []organizationrepo.Organization
	listNextToken string
	gotListCaller string
}

func (f *fakeOrgService) CreateOrganization(_ context.Context, name, createdBy, _ string) (organizationrepo.Organization, error) {
	f.gotCreateName, f.gotCreatedBy = name, createdBy
	if f.err != nil {
		return organizationrepo.Organization{}, f.err
	}
	return f.createResult, nil
}

func (f *fakeOrgService) GetOrganization(_ context.Context, id, callerID string) (organizationrepo.Organization, error) {
	f.gotGetID, f.gotGetCaller = id, callerID
	if f.err != nil {
		return organizationrepo.Organization{}, f.err
	}
	return f.getResult, nil
}

func (f *fakeOrgService) ListOrganizations(_ context.Context, callerID string, _ int, _ string) ([]organizationrepo.Organization, string, error) {
	f.gotListCaller = callerID
	if f.err != nil {
		return nil, "", f.err
	}
	return f.listResult, f.listNextToken, nil
}

// fakeMemberService is an in-memory double for the subset of
// *organization.MemberService the Connect handler needs.
type fakeMemberService struct {
	err error

	addResult                                              organizationrepo.Member
	gotAddOrgID, gotAddCaller, gotAddPrincipal, gotAddRole string

	gotRemoveOrgID, gotRemoveCaller, gotRemovePrincipal string

	listResult                  []organizationrepo.Member
	listNextToken               string
	gotListOrgID, gotListCaller string
}

func (f *fakeMemberService) AddMember(_ context.Context, organizationID, callerID, principalID, role string) (organizationrepo.Member, error) {
	f.gotAddOrgID, f.gotAddCaller, f.gotAddPrincipal, f.gotAddRole = organizationID, callerID, principalID, role
	if f.err != nil {
		return organizationrepo.Member{}, f.err
	}
	return f.addResult, nil
}

func (f *fakeMemberService) RemoveMember(_ context.Context, organizationID, callerID, principalID string) error {
	f.gotRemoveOrgID, f.gotRemoveCaller, f.gotRemovePrincipal = organizationID, callerID, principalID
	return f.err
}

func (f *fakeMemberService) ListMembers(_ context.Context, organizationID, callerID string, _ int, _ string) ([]organizationrepo.Member, string, error) {
	f.gotListOrgID, f.gotListCaller = organizationID, callerID
	if f.err != nil {
		return nil, "", f.err
	}
	return f.listResult, f.listNextToken, nil
}

func newOrgTestServer(orgs *fakeOrgService, members *fakeMemberService) *organization.Server {
	return organization.NewServer(orgs, members, testInternalProjectID)
}

func withCallerHeaders[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func TestServer_CreateOrganization_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	created := time.Unix(5000, 0)
	orgs := &fakeOrgService{createResult: organizationrepo.Organization{
		ID: "org-1", Name: "acme", CreatedBy: "user-1", CreatedAt: created, UpdatedAt: created,
	}}
	s := newOrgTestServer(orgs, &fakeMemberService{})

	// Act
	resp, err := s.CreateOrganization(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.CreateOrganizationRequest{Name: "acme"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	if resp.GetOrganizationId() != "org-1" || resp.GetName() != "acme" || resp.GetCreatedBy() != "user-1" {
		t.Fatalf("got %+v, want id=org-1 name=acme created_by=user-1", resp)
	}
	if orgs.gotCreateName != "acme" || orgs.gotCreatedBy != "user-1" {
		t.Fatalf("CreateOrganization called with name=%q created_by=%q, want acme/user-1", orgs.gotCreateName, orgs.gotCreatedBy)
	}
}

func TestServer_CreateOrganization_RejectsMissingCallerHeaders(t *testing.T) {
	// Arrange: no forwardauth headers set at all - callerPrincipalID must
	// fail closed rather than default to some principal.
	s := newOrgTestServer(&fakeOrgService{}, &fakeMemberService{})

	// Act
	_, err := s.CreateOrganization(connecttest.WithRequest(t, context.Background(), &organizationv1.CreateOrganizationRequest{Name: "acme"}))

	// Assert
	if err == nil {
		t.Fatalf("expected an error for missing caller headers")
	}
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("code = %v, want CodeUnauthenticated", connect.CodeOf(err))
	}
}

func TestServer_GetOrganization_UsesCallerFromHeaders(t *testing.T) {
	// Arrange
	orgs := &fakeOrgService{getResult: organizationrepo.Organization{ID: "org-1", Name: "acme"}}
	s := newOrgTestServer(orgs, &fakeMemberService{})

	// Act
	resp, err := s.GetOrganization(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.GetOrganizationRequest{OrganizationId: "org-1"})))

	// Assert
	if err != nil {
		t.Fatalf("GetOrganization: %v", err)
	}
	if resp.GetOrganizationId() != "org-1" {
		t.Fatalf("got id=%q, want org-1", resp.GetOrganizationId())
	}
	if orgs.gotGetID != "org-1" || orgs.gotGetCaller != "user-1" {
		t.Fatalf("GetOrganization called with id=%q caller=%q, want org-1/user-1", orgs.gotGetID, orgs.gotGetCaller)
	}
}

func TestServer_GetOrganization_MapsErrNotMemberToPermissionDenied(t *testing.T) {
	// Arrange
	orgs := &fakeOrgService{err: organization.ErrNotMember}
	s := newOrgTestServer(orgs, &fakeMemberService{})

	// Act
	_, err := s.GetOrganization(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.GetOrganizationRequest{OrganizationId: "org-1"})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v, want CodePermissionDenied", connect.CodeOf(err))
	}
}

func TestServer_GetOrganization_MapsErrNotFoundToCodeNotFound(t *testing.T) {
	// Arrange
	orgs := &fakeOrgService{err: organizationrepo.ErrNotFound}
	s := newOrgTestServer(orgs, &fakeMemberService{})

	// Act
	_, err := s.GetOrganization(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.GetOrganizationRequest{OrganizationId: "org-1"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("code = %v, want CodeNotFound", connect.CodeOf(err))
	}
}

func TestServer_ListOrganizations_TranslatesResponse(t *testing.T) {
	// Arrange
	orgs := &fakeOrgService{
		listResult:    []organizationrepo.Organization{{ID: "org-1", Name: "acme"}},
		listNextToken: "next",
	}
	s := newOrgTestServer(orgs, &fakeMemberService{})

	// Act
	resp, err := s.ListOrganizations(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.ListOrganizationsRequest{})))

	// Assert
	if err != nil {
		t.Fatalf("ListOrganizations: %v", err)
	}
	if len(resp.GetOrganizations()) != 1 || resp.GetOrganizations()[0].GetOrganizationId() != "org-1" || resp.GetNextPageToken() != "next" {
		t.Fatalf("got %+v, want 1 organization org-1/next", resp)
	}
	if orgs.gotListCaller != "user-1" {
		t.Fatalf("ListOrganizations called with caller=%q, want user-1", orgs.gotListCaller)
	}
}

func TestServer_AddMember_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	members := &fakeMemberService{addResult: organizationrepo.Member{OrganizationID: "org-1", PrincipalID: "new-member", Role: "member"}}
	s := newOrgTestServer(&fakeOrgService{}, members)

	// Act
	resp, err := s.AddMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.AddMemberRequest{
		OrganizationId: "org-1", PrincipalId: "new-member", Role: "member",
	})))

	// Assert
	if err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	if resp.GetOrganizationId() != "org-1" || resp.GetPrincipalId() != "new-member" || resp.GetRole() != "member" {
		t.Fatalf("got %+v, want org-1/new-member/member", resp)
	}
	if members.gotAddCaller != "user-1" {
		t.Fatalf("AddMember called with caller=%q, want user-1", members.gotAddCaller)
	}
}

func TestServer_AddMember_MapsErrNotOwnerToPermissionDenied(t *testing.T) {
	// Arrange
	members := &fakeMemberService{err: organization.ErrNotOwner}
	s := newOrgTestServer(&fakeOrgService{}, members)

	// Act
	_, err := s.AddMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.AddMemberRequest{OrganizationId: "org-1", PrincipalId: "new-member", Role: "member"})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v, want CodePermissionDenied", connect.CodeOf(err))
	}
}

func TestServer_RemoveMember_TranslatesRequest(t *testing.T) {
	// Arrange
	members := &fakeMemberService{}
	s := newOrgTestServer(&fakeOrgService{}, members)

	// Act
	_, err := s.RemoveMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.RemoveMemberRequest{OrganizationId: "org-1", PrincipalId: "member-1"})))

	// Assert
	if err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if members.gotRemoveOrgID != "org-1" || members.gotRemoveCaller != "user-1" || members.gotRemovePrincipal != "member-1" {
		t.Fatalf("RemoveMember called with org=%q caller=%q principal=%q, want org-1/user-1/member-1", members.gotRemoveOrgID, members.gotRemoveCaller, members.gotRemovePrincipal)
	}
}

func TestServer_RemoveMember_MapsErrLastOwnerToFailedPrecondition(t *testing.T) {
	// Arrange: db/organizationrepo's RemoveMember refuses to remove an
	// Organization's last owner - the Connect layer must surface that as a
	// FailedPrecondition (current state disallows the operation), not a
	// generic Internal error.
	members := &fakeMemberService{err: organizationrepo.ErrLastOwner}
	s := newOrgTestServer(&fakeOrgService{}, members)

	// Act
	_, err := s.RemoveMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.RemoveMemberRequest{OrganizationId: "org-1", PrincipalId: "owner-1"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v, want CodeFailedPrecondition", connect.CodeOf(err))
	}
}

func TestServer_ListMembers_TranslatesResponse(t *testing.T) {
	// Arrange
	members := &fakeMemberService{
		listResult:    []organizationrepo.Member{{OrganizationID: "org-1", PrincipalID: "owner-1", Role: "owner"}},
		listNextToken: "next",
	}
	s := newOrgTestServer(&fakeOrgService{}, members)

	// Act
	resp, err := s.ListMembers(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.ListMembersRequest{OrganizationId: "org-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	if len(resp.GetMembers()) != 1 || resp.GetMembers()[0].GetPrincipalId() != "owner-1" || resp.GetNextPageToken() != "next" {
		t.Fatalf("got %+v, want 1 member owner-1/next", resp)
	}
	if members.gotListOrgID != "org-1" || members.gotListCaller != "user-1" {
		t.Fatalf("ListMembers called with org=%q caller=%q, want org-1/user-1", members.gotListOrgID, members.gotListCaller)
	}
}

func TestServer_AddMember_MapsAnExistingMemberToAlreadyExists(t *testing.T) {
	members := &fakeMemberService{err: organizationrepo.ErrAlreadyMember}
	s := newOrgTestServer(&fakeOrgService{}, members)

	_, err := s.AddMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.AddMemberRequest{OrganizationId: "org-1", PrincipalId: "member-1", Role: "member"})))

	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("code = %v, want AlreadyExists", connect.CodeOf(err))
	}
}
