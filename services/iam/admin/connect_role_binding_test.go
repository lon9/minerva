package admin_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// fakeRoleBindingService is an in-memory double for the subset of
// *admin.RoleBindingService the Connect handler needs.
type fakeRoleBindingService struct {
	err error

	createID      string
	gotCreateArg  rbac.RoleBinding
	getResult     repo.RoleBinding
	gotGetID      string
	gotDeleteID   string
	listResult    []repo.RoleBinding
	listNextToken string

	// principalBindings is what ListByPrincipal returns (the bindings of one
	// principal, e.g. a Group, in a Project).
	principalBindings []rbac.RoleBinding
}

func (f *fakeRoleBindingService) Create(_ context.Context, binding rbac.RoleBinding) (string, error) {
	f.gotCreateArg = binding
	if f.err != nil {
		return "", f.err
	}
	return f.createID, nil
}

func (f *fakeRoleBindingService) Get(_ context.Context, id string) (repo.RoleBinding, error) {
	f.gotGetID = id
	if f.err != nil {
		return repo.RoleBinding{}, f.err
	}
	return f.getResult, nil
}

func (f *fakeRoleBindingService) Delete(_ context.Context, id string) error {
	f.gotDeleteID = id
	return f.err
}

func (f *fakeRoleBindingService) ListByPrincipal(_ context.Context, _ string, _ rbac.Principal) ([]rbac.RoleBinding, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.principalBindings, nil
}

func (f *fakeRoleBindingService) List(_ context.Context, _ string, _ int, _ string) ([]repo.RoleBinding, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	return f.listResult, f.listNextToken, nil
}

func newRoleBindingTestServer(bindings *fakeRoleBindingService, authz *fakePermissionChecker) *admin.Server {
	return admin.NewServer(nil, nil, nil, nil, nil, bindings, nil, nil, authz)
}

// withCallerHeaders sets the ForwardAuth principal headers requirePermission
// resolves the caller from - every mutating RPC test needs these set now
// that the RPC calls requirePermission before doing anything else.
func withCallerHeaders[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "caller-1")
	return req
}

func TestServer_CreateRoleBinding_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{createID: "binding-1"}
	authz := newAllowAllPermissionChecker()
	s := newRoleBindingTestServer(bindings, authz)

	// Act
	resp, err := s.CreateRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateRoleBindingRequest{
		ProjectId: "proj-1",
		Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "alice"},
		RoleId:    "role-1",
	})))

	// Assert
	if err != nil {
		t.Fatalf("CreateRoleBinding: %v", err)
	}
	wantBinding := rbac.RoleBinding{ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}, RoleID: "role-1"}
	if bindings.gotCreateArg != wantBinding {
		t.Fatalf("Create called with %+v, want %+v", bindings.gotCreateArg, wantBinding)
	}
	if resp.GetRoleBindingId() != "binding-1" || resp.GetProjectId() != "proj-1" || resp.GetRoleId() != "role-1" {
		t.Fatalf("resp = %+v, want id=binding-1 project_id=proj-1 role_id=role-1", resp)
	}
	if resp.GetPrincipal().GetPrincipalId() != "alice" {
		t.Fatalf("resp.Principal = %+v, want alice", resp.GetPrincipal())
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionRoleBindingCreate {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionRoleBindingCreate)
	}
}

func TestServer_CreateRoleBinding_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{createID: "binding-1"}
	authz := newDenyAllPermissionChecker()
	s := newRoleBindingTestServer(bindings, authz)

	// Act
	_, err := s.CreateRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateRoleBindingRequest{
		ProjectId: "proj-1",
		Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "alice"},
		RoleId:    "role-1",
	})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("expected Create not to be called, but got %+v", bindings.gotCreateArg)
	}
}

func TestServer_CreateRoleBinding_RejectsMissingPrincipalHeaderAsUnauthenticated(t *testing.T) {
	// Arrange: a caller who bypasses ForwardAuth entirely must never reach
	// CheckPermission at all, let alone the underlying Create.
	bindings := &fakeRoleBindingService{createID: "binding-1"}
	authz := newAllowAllPermissionChecker()
	s := newRoleBindingTestServer(bindings, authz)

	// Act
	_, err := s.CreateRoleBinding(connecttest.WithRequest(t, context.Background(), &iamv1.CreateRoleBindingRequest{ProjectId: "proj-1", RoleId: "role-1"}))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want a connect.Error with CodeUnauthenticated", err)
	}
	if authz.Calls != 0 {
		t.Fatalf("expected CheckPermission not to be called, but it was called %d times", authz.Calls)
	}
}

// TestServer_CreateRoleBinding_AlwaysRequiresCheckPermissionEvenForAServiceAccountCaller
// replaces the three ADR-0020 bootstrap-bypass tests this file used to have
// (BypassesCheckPermissionForTrustedServiceAccountBootstrappingNewProject/
// DoesNotBypassForUntrustedServiceAccount/
// DoesNotBypassWhenProjectAlreadyHasRoleBindings) - ADR-0025 supersedes that
// bypass entirely rather than merely restricting it further, so there is no
// longer any ServiceAccount-identity-based exception here at all: a
// ServiceAccount caller denied by CheckPermission is denied, full stop, same
// as a User caller (PlatformServer.GrantProjectAdminRole and GrantRoleToServiceGroup are the only
// remaining non-CheckPermission paths, see connect_platform_admin_test.go).
func TestServer_CreateRoleBinding_AlwaysRequiresCheckPermissionEvenForAServiceAccountCaller(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{createID: "binding-1"}
	authz := newDenyAllPermissionChecker()
	s := newRoleBindingTestServer(bindings, authz)

	req := &iamv1.CreateRoleBindingRequest{ProjectId: "new-proj", RoleId: "owner-role"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "sa-1")

	// Act
	_, err := s.CreateRoleBinding(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if authz.Calls != 1 {
		t.Fatalf("expected CheckPermission to be called once, got %d", authz.Calls)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("expected Create not to be called, but got %+v", bindings.gotCreateArg)
	}
}

func TestServer_DeleteRoleBinding_TranslatesRequest(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{getResult: repo.RoleBinding{ID: "binding-1", ProjectID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	s := newRoleBindingTestServer(bindings, authz)

	// Act
	_, err := s.DeleteRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteRoleBindingRequest{RoleBindingId: "binding-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteRoleBinding: %v", err)
	}
	if bindings.gotDeleteID != "binding-1" {
		t.Fatalf("Delete called with %q, want binding-1", bindings.gotDeleteID)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionRoleBindingDelete {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionRoleBindingDelete)
	}
}

func TestServer_DeleteRoleBinding_DeniesWhenCheckPermissionDisallowsAndNeverCallsDelete(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{getResult: repo.RoleBinding{ID: "binding-1", ProjectID: "proj-1"}}
	authz := newDenyAllPermissionChecker()
	s := newRoleBindingTestServer(bindings, authz)

	// Act
	_, err := s.DeleteRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteRoleBindingRequest{RoleBindingId: "binding-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if bindings.gotDeleteID != "" {
		t.Fatalf("expected Delete not to be called, but it was called with %q", bindings.gotDeleteID)
	}
}

func TestServer_ListRoleBindings_TranslatesResponseIncludingCreatedAt(t *testing.T) {
	// Arrange
	created := time.Unix(5000, 0)
	bindings := &fakeRoleBindingService{
		listResult: []repo.RoleBinding{
			{ID: "b1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalGroup, ID: "grp-1"}, RoleID: "role-1", CreatedAt: created},
		},
		listNextToken: "next",
	}
	authz := newAllowAllPermissionChecker()
	s := newRoleBindingTestServer(bindings, authz)

	// Act
	resp, err := s.ListRoleBindings(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListRoleBindingsRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListRoleBindings: %v", err)
	}
	if len(resp.GetRoleBindings()) != 1 || resp.GetNextPageToken() != "next" {
		t.Fatalf("resp = %+v, want 1 binding and next_page_token=next", resp)
	}
	got := resp.GetRoleBindings()[0]
	if got.GetRoleBindingId() != "b1" || got.GetPrincipal().GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP || !got.GetCreateTime().AsTime().Equal(created) {
		t.Fatalf("roleBindings[0] = %+v, want id=b1 principal_type=GROUP created_at=%v", got, created)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionRoleBindingRead {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionRoleBindingRead)
	}
}

func TestServer_ListRoleBindings_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{listResult: []repo.RoleBinding{{ID: "b1"}}}
	s := newRoleBindingTestServer(bindings, newDenyAllPermissionChecker())

	// Act
	_, err := s.ListRoleBindings(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListRoleBindingsRequest{ProjectId: "proj-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

// fakeTrustedServiceAccounts is an in-memory double for the registry lookup
// that tells which service accounts are trusted system services.
type fakeTrustedServiceAccounts struct {
	trusted map[string]bool
	err     error
}

func (f *fakeTrustedServiceAccounts) FilterRegistered(_ context.Context, ids []string) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	var out []string
	for _, id := range ids {
		if f.trusted[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

func newTrustedAwareRoleBindingTestServer(bindings *fakeRoleBindingService, trusted *fakeTrustedServiceAccounts) *admin.Server {
	return admin.NewServer(nil, nil, nil, nil, nil, bindings, nil, nil, newAllowAllPermissionChecker(), admin.WithTrustedServiceAccounts(trusted))
}

func TestServer_DeleteRoleBinding_RefusesBindingOfTrustedServiceAccount(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{getResult: repo.RoleBinding{
		ID: "binding-1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-trusted"},
	}}
	s := newTrustedAwareRoleBindingTestServer(bindings, &fakeTrustedServiceAccounts{trusted: map[string]bool{"sa-trusted": true}})

	// Act
	_, err := s.DeleteRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteRoleBindingRequest{RoleBindingId: "binding-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want a connect.Error with CodeFailedPrecondition", err)
	}
	if bindings.gotDeleteID != "" {
		t.Fatalf("expected Delete not to be called, but it was called with %q", bindings.gotDeleteID)
	}
}

func TestServer_DeleteRoleBinding_AllowsBindingOfOrdinaryServiceAccount(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{getResult: repo.RoleBinding{
		ID: "binding-1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-tenant"},
	}}
	s := newTrustedAwareRoleBindingTestServer(bindings, &fakeTrustedServiceAccounts{trusted: map[string]bool{"sa-trusted": true}})

	// Act
	_, err := s.DeleteRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteRoleBindingRequest{RoleBindingId: "binding-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteRoleBinding: %v", err)
	}
	if bindings.gotDeleteID != "binding-1" {
		t.Fatalf("Delete called with %q, want binding-1", bindings.gotDeleteID)
	}
}

func TestServer_DeleteRoleBinding_FailsClosedWhenRegistryLookupFails(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{getResult: repo.RoleBinding{
		ID: "binding-1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-1"},
	}}
	s := newTrustedAwareRoleBindingTestServer(bindings, &fakeTrustedServiceAccounts{err: errors.New("db down")})

	// Act
	_, err := s.DeleteRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteRoleBindingRequest{RoleBindingId: "binding-1"})))

	// Assert
	if err == nil {
		t.Fatal("DeleteRoleBinding succeeded, want an error when the registry cannot be read")
	}
	if bindings.gotDeleteID != "" {
		t.Fatalf("expected Delete not to be called, but it was called with %q", bindings.gotDeleteID)
	}
}

func TestServer_ListRoleBindings_MarksBindingsOfTrustedServiceAccountsSystemManaged(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{listResult: []repo.RoleBinding{
		{ID: "b1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-trusted"}},
		{ID: "b2", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-tenant"}},
		{ID: "b3", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "sa-trusted"}},
	}}
	s := newTrustedAwareRoleBindingTestServer(bindings, &fakeTrustedServiceAccounts{trusted: map[string]bool{"sa-trusted": true}})

	// Act
	resp, err := s.ListRoleBindings(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListRoleBindingsRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListRoleBindings: %v", err)
	}
	got := map[string]bool{}
	for _, b := range resp.GetRoleBindings() {
		got[b.GetRoleBindingId()] = b.GetSystemManaged()
	}
	want := map[string]bool{"b1": true, "b2": false, "b3": false}
	for id, w := range want {
		if got[id] != w {
			t.Fatalf("system_managed[%s] = %v, want %v (all: %v)", id, got[id], w, got)
		}
	}
}

// fakeGroupsInProject is an in-memory double for the lookup that tells which
// groups live in a given Project; the internal Project's groups are the
// per-service groups (ADR-0098).
type fakeGroupsInProject struct {
	byProject map[string]map[string]bool
	err       error
}

func (f *fakeGroupsInProject) FilterInProject(_ context.Context, projectID string, groupIDs []string) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	var out []string
	for _, id := range groupIDs {
		if f.byProject[projectID][id] {
			out = append(out, id)
		}
	}
	return out, nil
}

const internalProjectForServiceGroups = "internal-proj"

func newServiceGroupAwareRoleBindingTestServer(bindings *fakeRoleBindingService, groups *fakeGroupsInProject) *admin.Server {
	return admin.NewServer(nil, nil, nil, nil, nil, bindings, nil, nil, newAllowAllPermissionChecker(),
		admin.WithServiceGroups(groups, internalProjectForServiceGroups))
}

func serviceGroupFixture() *fakeGroupsInProject {
	return &fakeGroupsInProject{byProject: map[string]map[string]bool{internalProjectForServiceGroups: {"grp-service": true}}}
}

func TestServer_DeleteRoleBinding_RefusesBindingOfServiceGroup(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{getResult: repo.RoleBinding{
		ID: "binding-1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalGroup, ID: "grp-service"},
	}}
	s := newServiceGroupAwareRoleBindingTestServer(bindings, serviceGroupFixture())

	// Act
	_, err := s.DeleteRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteRoleBindingRequest{RoleBindingId: "binding-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want a connect.Error with CodeFailedPrecondition", err)
	}
	if bindings.gotDeleteID != "" {
		t.Fatalf("expected Delete not to be called, but it was called with %q", bindings.gotDeleteID)
	}
}

func TestServer_DeleteRoleBinding_AllowsBindingOfTenantGroup(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{getResult: repo.RoleBinding{
		ID: "binding-1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalGroup, ID: "grp-tenant"},
	}}
	s := newServiceGroupAwareRoleBindingTestServer(bindings, serviceGroupFixture())

	// Act
	_, err := s.DeleteRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteRoleBindingRequest{RoleBindingId: "binding-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteRoleBinding: %v", err)
	}
	if bindings.gotDeleteID != "binding-1" {
		t.Fatalf("Delete called with %q, want binding-1", bindings.gotDeleteID)
	}
}

func TestServer_DeleteRoleBinding_FailsClosedWhenServiceGroupLookupFails(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{getResult: repo.RoleBinding{
		ID: "binding-1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalGroup, ID: "grp-1"},
	}}
	s := newServiceGroupAwareRoleBindingTestServer(bindings, &fakeGroupsInProject{err: errors.New("db down")})

	// Act
	_, err := s.DeleteRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteRoleBindingRequest{RoleBindingId: "binding-1"})))

	// Assert
	if err == nil {
		t.Fatal("DeleteRoleBinding succeeded, want an error when the groups cannot be read")
	}
	if bindings.gotDeleteID != "" {
		t.Fatalf("expected Delete not to be called, but it was called with %q", bindings.gotDeleteID)
	}
}

func TestServer_ListRoleBindings_MarksBindingsOfServiceGroupsSystemManaged(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{listResult: []repo.RoleBinding{
		{ID: "b1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalGroup, ID: "grp-service"}},
		{ID: "b2", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalGroup, ID: "grp-tenant"}},
		{ID: "b3", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "grp-service"}},
	}}
	s := newServiceGroupAwareRoleBindingTestServer(bindings, serviceGroupFixture())

	// Act
	resp, err := s.ListRoleBindings(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListRoleBindingsRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListRoleBindings: %v", err)
	}
	got := map[string]bool{}
	for _, b := range resp.GetRoleBindings() {
		got[b.GetRoleBindingId()] = b.GetSystemManaged()
	}
	want := map[string]bool{"b1": true, "b2": false, "b3": false}
	for id, w := range want {
		if got[id] != w {
			t.Fatalf("system_managed[%s] = %v, want %v (all: %v)", id, got[id], w, got)
		}
	}
}

// newPlainRoleBindingTestServer has no trusted-service or service-group lookups:
// the protection of a Project's own Project agent needs none (ADR-0132).
func newPlainRoleBindingTestServer(bindings *fakeRoleBindingService) *admin.Server {
	return admin.NewServer(nil, nil, nil, nil, nil, bindings, nil, nil, newAllowAllPermissionChecker())
}

func TestServer_DeleteRoleBinding_RefusesBindingOfTheProjectsOwnProjectAgent(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{getResult: repo.RoleBinding{
		ID: "binding-1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: "proj-1"},
	}}
	s := newPlainRoleBindingTestServer(bindings)

	// Act
	_, err := s.DeleteRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteRoleBindingRequest{RoleBindingId: "binding-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want a connect.Error with CodeFailedPrecondition", err)
	}
	if bindings.gotDeleteID != "" {
		t.Fatalf("expected Delete not to be called, but it was called with %q", bindings.gotDeleteID)
	}
}

func TestServer_DeleteRoleBinding_AllowsBindingOfAnotherProjectsProjectAgent(t *testing.T) {
	// Arrange: a share granted by this Project's owner to project-2's agent
	bindings := &fakeRoleBindingService{getResult: repo.RoleBinding{
		ID: "binding-1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: "proj-2"},
	}}
	s := newPlainRoleBindingTestServer(bindings)

	// Act
	_, err := s.DeleteRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteRoleBindingRequest{RoleBindingId: "binding-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteRoleBinding: %v", err)
	}
	if bindings.gotDeleteID != "binding-1" {
		t.Fatalf("Delete called with %q, want binding-1", bindings.gotDeleteID)
	}
}

func TestServer_ListRoleBindings_MarksTheProjectsOwnProjectAgentBindingSystemManaged(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{listResult: []repo.RoleBinding{
		{ID: "b1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: "proj-1"}},
		{ID: "b2", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: "proj-2"}},
	}}
	s := newPlainRoleBindingTestServer(bindings)

	// Act
	resp, err := s.ListRoleBindings(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListRoleBindingsRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListRoleBindings: %v", err)
	}
	got := map[string]bool{}
	for _, b := range resp.GetRoleBindings() {
		got[b.GetRoleBindingId()] = b.GetSystemManaged()
	}
	if !got["b1"] || got["b2"] {
		t.Fatalf("system_managed = %v, want b1 true and b2 false", got)
	}
}
