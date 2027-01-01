package admin_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// fakeUserService is an in-memory double for the subset of *admin.UserService
// the Connect handler needs, decoupled from repo.UserRepository so the
// handler's proto translation can be unit tested without a database (mirrors
// services/iam/authz/grpc_server_test.go's fakeAuthzService pattern).
type fakeUserService struct {
	users           map[string]repo.User
	err             error
	gotID           string
	byIDsCalledWith []string
}

func (f *fakeUserService) GetUser(_ context.Context, id string) (repo.User, error) {
	f.gotID = id
	if f.err != nil {
		return repo.User{}, f.err
	}
	u, ok := f.users[id]
	if !ok {
		return repo.User{}, repo.ErrNotFound
	}
	return u, nil
}

func (f *fakeUserService) ListUsersByIDs(_ context.Context, ids []string) ([]repo.User, error) {
	f.byIDsCalledWith = ids
	if f.err != nil {
		return nil, f.err
	}
	var out []repo.User
	for _, id := range ids {
		if u, ok := f.users[id]; ok {
			out = append(out, u)
		}
	}
	return out, nil
}

// fakeOrganizationMembers stands in for Organization Service's
// OrganizationPlatformAdminService (the membership check and the member id
// listing ListUsers is scoped by).
type fakeOrganizationMembers struct {
	members       map[string]map[string]bool // organization id -> principal id set
	checkErr      error
	listErr       error
	listCalled    bool
	listOrgID     string
	listPageSize  int
	listPageToken string
	listIDs       []string
	listNextToken string
}

func (f *fakeOrganizationMembers) CheckMembership(_ context.Context, organizationID, principalID string) (bool, error) {
	if f.checkErr != nil {
		return false, f.checkErr
	}
	return f.members[organizationID][principalID], nil
}

func (f *fakeOrganizationMembers) ListMemberPrincipalIDs(_ context.Context, organizationID string, pageSize int, pageToken string) ([]string, string, error) {
	f.listCalled = true
	f.listOrgID, f.listPageSize, f.listPageToken = organizationID, pageSize, pageToken
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	return f.listIDs, f.listNextToken, nil
}

func newTestServer(users *fakeUserService, opts ...admin.ServerOption) *admin.Server {
	return admin.NewServer(users, nil, nil, nil, nil, nil, nil, nil, nil, opts...)
}

func TestServer_GetCurrentUser_ResolvesPrincipalFromForwardAuthHeaderNotRequestField(t *testing.T) {
	// Arrange: GetCurrentUserRequest carries no fields at all - the caller's
	// identity must come from Traefik's ForwardAuth headers, never a
	// request argument (web-console-design.md 9章).
	users := &fakeUserService{users: map[string]repo.User{
		"user-1": {ID: "user-1", Email: "alice@example.com", CreatedAt: time.Unix(1000, 0)},
	}}
	s := newTestServer(users)
	req := &iamv1.GetCurrentUserRequest{}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	// Act
	resp, err := s.GetCurrentUser(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("GetCurrentUser: %v", err)
	}
	if resp.GetUserId() != "user-1" || resp.GetEmail() != "alice@example.com" {
		t.Fatalf("resp = %+v, want user-1/alice@example.com", resp)
	}
	if users.gotID != "user-1" {
		t.Fatalf("UserService.GetUser called with id %q, want %q", users.gotID, "user-1")
	}
}

func TestServer_GetCurrentUser_RejectsMissingPrincipalHeaderAsUnauthenticated(t *testing.T) {
	// Arrange: ForwardAuth is fail-closed at the edge (ADR-0012), but this
	// handler must not trust that blindly - a request reaching it with no
	// principal header must still be rejected rather than panicking or
	// looking up an empty id.
	users := &fakeUserService{}
	s := newTestServer(users)
	req := &iamv1.GetCurrentUserRequest{}

	// Act
	_, err := s.GetCurrentUser(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want a connect.Error with CodeUnauthenticated", err)
	}
	if users.gotID != "" {
		t.Fatalf("expected GetUser not to be called, but it was called with id %q", users.gotID)
	}
}

func listUsersRequest(callerID string, msg *iamv1.ListUsersRequest) *iamv1.ListUsersRequest {
	req := msg
	if callerID != "" {
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, callerID)
	}
	return req
}

func TestServer_ListUsers_ReturnsOnlyTheOrganizationsMembersWithTheirPageToken(t *testing.T) {
	// Arrange: user-3 exists in IAM but is not a member of org-1.
	users := &fakeUserService{users: map[string]repo.User{
		"user-1": {ID: "user-1", Email: "a@example.com"},
		"user-2": {ID: "user-2", Email: "b@example.com"},
		"user-3": {ID: "user-3", Email: "outsider@example.com"},
	}}
	orgs := &fakeOrganizationMembers{
		members:       map[string]map[string]bool{"org-1": {"user-1": true}},
		listIDs:       []string{"user-1", "user-2"},
		listNextToken: "next-token",
	}
	s := newTestServer(users, admin.WithOrganizationMembers(orgs))

	// Act
	resp, err := s.ListUsers(connecttest.WithRequest(t, context.Background(), listUsersRequest("user-1", &iamv1.ListUsersRequest{OrganizationId: "org-1", PageSize: 10, PageToken: "cur-token"})))

	// Assert
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if orgs.listOrgID != "org-1" || orgs.listPageSize != 10 || orgs.listPageToken != "cur-token" {
		t.Fatalf("member listing called with (%q, %d, %q), want (org-1, 10, cur-token)", orgs.listOrgID, orgs.listPageSize, orgs.listPageToken)
	}
	got := resp.GetUsers()
	if len(got) != 2 || got[0].GetEmail() != "a@example.com" || got[1].GetEmail() != "b@example.com" {
		t.Fatalf("users = %v, want the two org-1 members only", got)
	}
	if resp.GetNextPageToken() != "next-token" {
		t.Fatalf("next_page_token = %q, want next-token", resp.GetNextPageToken())
	}
}

func TestServer_ListUsers_DeniesACallerWhoIsNotAMemberOfTheOrganization(t *testing.T) {
	// Arrange
	users := &fakeUserService{users: map[string]repo.User{"user-2": {ID: "user-2", Email: "b@example.com"}}}
	orgs := &fakeOrganizationMembers{
		members: map[string]map[string]bool{"org-1": {"user-2": true}},
		listIDs: []string{"user-2"},
	}
	s := newTestServer(users, admin.WithOrganizationMembers(orgs))

	// Act: user-9 belongs to no organization.
	_, err := s.ListUsers(connecttest.WithRequest(t, context.Background(), listUsersRequest("user-9", &iamv1.ListUsersRequest{OrganizationId: "org-1"})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v, want CodePermissionDenied", connect.CodeOf(err))
	}
	if orgs.listCalled || users.byIDsCalledWith != nil {
		t.Fatalf("members were looked up for a non-member caller (listCalled=%v, users=%v)", orgs.listCalled, users.byIDsCalledWith)
	}
}

func TestServer_ListUsers_FailsClosedWhenTheMembershipCheckErrors(t *testing.T) {
	// Arrange
	users := &fakeUserService{}
	orgs := &fakeOrganizationMembers{checkErr: errors.New("organization service unreachable")}
	s := newTestServer(users, admin.WithOrganizationMembers(orgs))

	// Act
	_, err := s.ListUsers(connecttest.WithRequest(t, context.Background(), listUsersRequest("user-1", &iamv1.ListUsersRequest{OrganizationId: "org-1"})))

	// Assert
	if err == nil {
		t.Fatal("ListUsers succeeded despite the membership check failing")
	}
	if orgs.listCalled {
		t.Fatal("members were listed although the caller's membership could not be confirmed")
	}
}

func TestServer_ListUsers_RejectsAMissingOrganizationID(t *testing.T) {
	// Arrange
	orgs := &fakeOrganizationMembers{}
	s := newTestServer(&fakeUserService{}, admin.WithOrganizationMembers(orgs))

	// Act
	_, err := s.ListUsers(connecttest.WithRequest(t, context.Background(), listUsersRequest("user-1", &iamv1.ListUsersRequest{})))

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want CodeInvalidArgument", connect.CodeOf(err))
	}
}

func TestServer_ListUsers_RejectsAMissingPrincipalHeaderAsUnauthenticated(t *testing.T) {
	// Arrange
	s := newTestServer(&fakeUserService{}, admin.WithOrganizationMembers(&fakeOrganizationMembers{}))

	// Act
	_, err := s.ListUsers(connecttest.WithRequest(t, context.Background(), listUsersRequest("", &iamv1.ListUsersRequest{OrganizationId: "org-1"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("code = %v, want CodeUnauthenticated", connect.CodeOf(err))
	}
}

func TestServer_ListUsers_IsUnimplementedWhenOrganizationMembershipIsNotConfigured(t *testing.T) {
	// Arrange: without Organization Service wired in, no scope can be
	// verified, so the RPC must refuse rather than list everyone.
	s := newTestServer(&fakeUserService{users: map[string]repo.User{"user-1": {ID: "user-1"}}})

	// Act
	_, err := s.ListUsers(connecttest.WithRequest(t, context.Background(), listUsersRequest("user-1", &iamv1.ListUsersRequest{OrganizationId: "org-1"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want CodeUnimplemented", connect.CodeOf(err))
	}
}
