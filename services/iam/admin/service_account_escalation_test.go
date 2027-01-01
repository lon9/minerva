package admin_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/connecttest"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeAncestors maps a principal ID to the groups that transitively contain it.
type fakeAncestors map[string][]string

func (f fakeAncestors) ResolveAncestorGroupIDs(_ context.Context, p rbac.Principal) ([]string, error) {
	return f[p.ID], nil
}

// bindingsByPrincipal lists each principal's own RoleBindings.
type bindingsByPrincipal struct {
	*fakeRoleBindingService
	roleOf       map[string]string // principal ID -> role ID
	err          error
	askedProject string
}

func (f *bindingsByPrincipal) ListByPrincipal(_ context.Context, projectID string, p rbac.Principal) ([]rbac.RoleBinding, error) {
	f.askedProject = projectID
	if f.err != nil {
		return nil, f.err
	}
	roleID, ok := f.roleOf[p.ID]
	if !ok {
		return nil, nil
	}
	return []rbac.RoleBinding{{ProjectID: projectID, Principal: p, RoleID: roleID}}, nil
}

type rolesByID struct {
	*fakeRoleService
	roles map[string]repo.Role
}

func (f *rolesByID) Get(_ context.Context, id string) (repo.Role, error) { return f.roles[id], nil }

type fakeTrusted []string

func (f fakeTrusted) FilterRegistered(_ context.Context, ids []string) ([]string, error) {
	var out []string
	for _, id := range ids {
		for _, t := range f {
			if t == id {
				out = append(out, id)
			}
		}
	}
	return out, nil
}

// delegatedSAManager may manage ServiceAccounts and deploy, nothing else.
func delegatedSAManager() *authztest.FakePermissionChecker {
	return authztest.NewAllowOnlyPermissionChecker(
		admin.PermissionServiceAccountRotateKey, admin.PermissionWorkloadIdentityBindingCreate, "application.deploy")
}

// escalationRoles holds "deploy-only" (deploy) and "admin" (deploy and delete).
func escalationRoles(t *testing.T) *rolesByID {
	t.Helper()
	catalog, err := rbac.NewCatalog(escalationCatalog().entries)
	if err != nil {
		t.Fatal(err)
	}
	deploy, err := catalog.ToPermissionSet([]string{"application.deploy"})
	if err != nil {
		t.Fatal(err)
	}
	return &rolesByID{fakeRoleService: &fakeRoleService{}, roles: map[string]repo.Role{
		"deploy-only": {ID: "deploy-only", Name: "deploy-only", Permissions: deploy},
		"admin":       escalationRole(t),
	}}
}

// Holding a ServiceAccount's key, or running as it, is holding its permissions, so both ways of
// getting there are bounded by what the caller holds (N-3, SEC-007). They are read from the
// bindings, not from the effective permissions, which a Project pending deletion narrows.
func TestServer_TakingOverAServiceAccountNeedsEveryPermissionItHolds(t *testing.T) {
	for name, tc := range map[string]struct {
		roleOf    map[string]string
		ancestors fakeAncestors
		listErr   error
		trusted   fakeTrusted
		refused   bool
		says      string
	}{
		"an account with no roles":                 {},
		"an account holding what the caller holds": {roleOf: map[string]string{"sa-1": "deploy-only"}},
		"a stronger account":                       {roleOf: map[string]string{"sa-1": "admin"}, refused: true, says: "application.delete"},
		"stronger through a group's parent group":  {roleOf: map[string]string{"parent": "admin"}, ancestors: fakeAncestors{"sa-1": {"child", "parent"}}, refused: true, says: "application.delete"},
		"the account's bindings cannot be read":    {listErr: errors.New("db down"), refused: true},
		"a trusted system service":                 {trusted: fakeTrusted{"sa-1"}, refused: true, says: "trusted system service"},
	} {
		check := func(t *testing.T, err error, done bool) {
			t.Helper()
			if !tc.refused {
				if err != nil || !done {
					t.Fatalf("err = %v, done = %v, want it done", err, done)
				}
				return
			}
			if err == nil || done {
				t.Fatalf("err = %v, done = %v, want a refusal and nothing done", err, done)
			}
			if tc.says != "" && (connect.CodeOf(err) != connect.CodePermissionDenied || !strings.Contains(err.Error(), tc.says)) {
				t.Fatalf("err = %v, want PermissionDenied naming %q", err, tc.says)
			}
		}
		newBindings := func() *bindingsByPrincipal {
			return &bindingsByPrincipal{fakeRoleBindingService: &fakeRoleBindingService{}, roleOf: tc.roleOf, err: tc.listErr}
		}
		options := func(extra ...admin.ServerOption) []admin.ServerOption {
			return append(extra, admin.WithRoleBindingValidation(tc.ancestors), admin.WithTrustedServiceAccounts(tc.trusted))
		}

		t.Run("rotate the key of "+name, func(t *testing.T) {
			accounts := &fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1"}, rotateSecret: "secret"}
			bindings := newBindings()
			s := admin.NewServer(nil, accounts, nil, nil, escalationRoles(t), bindings, escalationCatalog(), nil, delegatedSAManager(), options()...)

			resp, err := s.RotateServiceAccountKey(connecttest.WithRequest(t, context.Background(),
				withCallerHeaders(&iamv1.RotateServiceAccountKeyRequest{ServiceAccountId: "sa-1"})))

			check(t, err, resp.GetClientSecret() == "secret")
			if len(tc.trusted) == 0 && bindings.askedProject != "proj-1" {
				t.Fatalf("read the account's bindings in %q, want its own Project", bindings.askedProject)
			}
		})

		t.Run("say ahead of binding a workload to "+name, func(t *testing.T) {
			authz := authztest.NewAllowOnlyPermissionChecker(
				admin.PermissionRoleBindingRead, admin.PermissionWorkloadIdentityBindingCreate, "application.deploy")
			s := admin.NewServer(nil, nil, nil, nil, escalationRoles(t), newBindings(), escalationCatalog(), nil, authz, options()...)

			resp, err := s.ListServiceAccountPermissions(connecttest.WithRequest(t, context.Background(),
				withCallerHeaders(&iamv1.ListServiceAccountPermissionsRequest{ProjectId: "proj-1", ServiceAccountId: testServiceAccountID})))

			if tc.listErr != nil {
				if err == nil {
					t.Fatal("want the failed read reported")
				}
				return
			}
			if err != nil {
				t.Fatalf("ListServiceAccountPermissions: %v", err)
			}
			if tc.roleOf != nil || tc.trusted != nil {
				return // the table's account is sa-1; see the case below
			}
			if resp.GetDelegationRefusal() != "" {
				t.Fatalf("refusal = %q, want none", resp.GetDelegationRefusal())
			}
		})

		t.Run("bind a workload to "+name, func(t *testing.T) {
			h := newBindingHarness(newAllowAllPermissionChecker())
			s := admin.NewServer(nil, h.accounts, nil, nil, escalationRoles(t), newBindings(), escalationCatalog(), nil, delegatedSAManager(),
				options(admin.WithWorkloadIdentityBindings(h.bindings, h.ownership, h.fnOwnership))...)

			_, err := s.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createFunctionBindingRequest()))

			check(t, err, h.bindings.createCalls == 1)
		})
	}
}

// Joining a group also grants what the groups containing it grant.
func TestServer_AddGroupMember_CountsTheRolesOfParentGroups(t *testing.T) {
	bindings := &bindingsByPrincipal{fakeRoleBindingService: &fakeRoleBindingService{}, roleOf: map[string]string{"parent": "admin"}}
	members := &fakeGroupMembershipConnectService{}
	groups := &fakeGroupService{getGroup: repo.Group{ID: delegationGroupID, ProjectID: delegationProjectID, Name: "child"}}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.groupmembers.create", "application.deploy")
	s := admin.NewServer(nil, nil, groups, members, escalationRoles(t), bindings, escalationCatalog(), nil, authz,
		admin.WithRoleBindingValidation(fakeAncestors{delegationGroupID: {"parent"}}))

	err := addMemberToDelegationGroup(t, s)

	if connect.CodeOf(err) != connect.CodePermissionDenied || !strings.Contains(err.Error(), "application.delete") {
		t.Fatalf("err = %v, want PermissionDenied naming application.delete", err)
	}
}

func TestServer_ListServiceAccountPermissions_SaysWhyTheCallerCouldNotBindIt(t *testing.T) {
	authz := authztest.NewAllowOnlyPermissionChecker(admin.PermissionRoleBindingRead, "application.deploy")
	bindings := &bindingsByPrincipal{fakeRoleBindingService: &fakeRoleBindingService{}, roleOf: map[string]string{testServiceAccountID: "admin"}}
	s := admin.NewServer(nil, nil, nil, nil, escalationRoles(t), bindings, escalationCatalog(), nil, authz,
		admin.WithRoleBindingValidation(fakeAncestors{}), admin.WithTrustedServiceAccounts(fakeTrusted{}))

	resp, err := s.ListServiceAccountPermissions(connecttest.WithRequest(t, context.Background(),
		withCallerHeaders(&iamv1.ListServiceAccountPermissionsRequest{ProjectId: "proj-1", ServiceAccountId: testServiceAccountID})))

	if err != nil {
		t.Fatalf("ListServiceAccountPermissions: %v", err)
	}
	if !strings.Contains(resp.GetDelegationRefusal(), "application.delete") {
		t.Fatalf("refusal = %q, want the permission the caller lacks", resp.GetDelegationRefusal())
	}
}
