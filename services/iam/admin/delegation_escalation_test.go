package admin_test

import (
	"context"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

// IMP-24 (CF-11, SEC-007): a caller holding only a delegated admin permission
// (iam.role.*, iam.groupmembers.create) must not be able to give anyone, themselves
// included, a permission they do not hold.

const (
	delegationProjectID = "0b9f0c1e-7a47-4b86-a0d2-6d3d4b4b2a10"
	delegationGroupID   = "c2f4d6a8-1d2e-4f3a-9b5c-7e8f9a0b1c2d"
)

func delegationCustomRole(t *testing.T, keys ...string) repo.Role {
	t.Helper()
	catalog, err := rbac.NewCatalog(escalationCatalog().entries)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	perms, err := catalog.ToPermissionSet(keys)
	if err != nil {
		t.Fatalf("permission set: %v", err)
	}
	project := delegationProjectID
	return repo.Role{ID: validationRoleID, Type: "custom", ProjectID: &project, Name: "delegated", Permissions: perms}
}

func delegationRoleServer(roles *fakeRoleService, authz *authztest.FakePermissionChecker) *admin.Server {
	return admin.NewServer(nil, nil, nil, nil, roles, &fakeRoleBindingService{}, escalationCatalog(), nil, authz,
		admin.WithRoleBindingValidation(fakeAncestors{}))
}

func TestServer_CreateCustomRole_CannotCarryAPermissionTheCallerLacks(t *testing.T) {
	// Arrange: iam.roles.create and deploy, but not delete
	roles := &fakeRoleService{createRole: delegationCustomRole(t, "application.deploy")}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.roles.create", "application.deploy")
	s := delegationRoleServer(roles, authz)

	// Act
	_, err := s.CreateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateCustomRoleRequest{
		ProjectId: delegationProjectID, Name: "grab", PermissionKeys: []string{"application.deploy", "application.delete"},
	})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v (%v), want PermissionDenied", connect.CodeOf(err), err)
	}
	if err == nil || !strings.Contains(err.Error(), "application.delete") {
		t.Fatalf("the error should name the permission the caller lacks, got %v", err)
	}
	if roles.gotCreateName != "" {
		t.Fatalf("an escalating role must not be created, got %q", roles.gotCreateName)
	}
}

func TestServer_CreateCustomRole_AllowsPermissionsTheCallerHolds(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{createRole: delegationCustomRole(t, "application.deploy")}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.roles.create", "application.deploy")
	s := delegationRoleServer(roles, authz)

	// Act
	_, err := s.CreateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateCustomRoleRequest{
		ProjectId: delegationProjectID, Name: "ok", PermissionKeys: []string{"application.deploy"},
	})))

	// Assert
	if err != nil {
		t.Fatalf("CreateCustomRole: %v", err)
	}
	if roles.gotCreateName != "ok" {
		t.Fatalf("role not created")
	}
}

func TestServer_UpdateCustomRole_CannotAddAPermissionTheCallerLacks(t *testing.T) {
	// Arrange: the role holds deploy; the caller may update roles and deploy,
	// and tries to add delete (to a role that may already be bound to them).
	roles := &fakeRoleService{getRole: delegationCustomRole(t, "application.deploy")}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.roles.update", "application.deploy")
	s := delegationRoleServer(roles, authz)

	// Act
	_, err := s.UpdateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.UpdateCustomRoleRequest{RoleId: validationRoleID, Resource: &iamv1.Role{Etag: admin.RoleETag(roles.getRole), Name: "x", PermissionKeys: []string{"application.deploy", "application.delete"}}, UpdateMask: roleFullMask})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v (%v), want PermissionDenied", connect.CodeOf(err), err)
	}
	if roles.gotUpdateID != "" {
		t.Fatalf("an escalating update must not be applied")
	}
}

func TestServer_UpdateCustomRole_MayKeepAPermissionTheRoleAlreadyHasAndRemoveOthers(t *testing.T) {
	// Arrange: the role already carries delete, which the caller lacks. Keeping
	// it grants nothing new, so the caller may still trim the role down.
	roles := &fakeRoleService{
		getRole:    delegationCustomRole(t, "application.deploy", "application.delete"),
		updateRole: delegationCustomRole(t, "application.delete"),
	}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.roles.update")
	s := delegationRoleServer(roles, authz)

	// Act
	_, err := s.UpdateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.UpdateCustomRoleRequest{RoleId: validationRoleID, Resource: &iamv1.Role{Etag: admin.RoleETag(roles.getRole), Name: "x", PermissionKeys: []string{"application.delete"}}, UpdateMask: roleFullMask})))

	// Assert
	if err != nil {
		t.Fatalf("UpdateCustomRole: %v", err)
	}
	if roles.gotUpdateID != validationRoleID {
		t.Fatalf("update not applied")
	}
}

func TestServer_UpdateCustomRole_FailsClosedWhenAHeldPermissionCannotBeChecked(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{getRole: delegationCustomRole(t)}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.roles.update")
	authz.ErrForKey = map[string]error{"application.deploy": context.DeadlineExceeded}
	s := delegationRoleServer(roles, authz)

	// Act
	_, err := s.UpdateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.UpdateCustomRoleRequest{RoleId: validationRoleID, Resource: &iamv1.Role{Etag: admin.RoleETag(roles.getRole), Name: "x", PermissionKeys: []string{"application.deploy"}}, UpdateMask: roleFullMask})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v (%v), want PermissionDenied", connect.CodeOf(err), err)
	}
	if roles.gotUpdateID != "" {
		t.Fatalf("the update must not be applied when the check failed")
	}
}

func delegationGroupServer(bindings *fakeRoleBindingService, roles *fakeRoleService, members *fakeGroupMembershipConnectService, authz *authztest.FakePermissionChecker) *admin.Server {
	groups := &fakeGroupService{getGroup: repo.Group{ID: delegationGroupID, ProjectID: delegationProjectID, Name: "g"}}
	return admin.NewServer(nil, nil, groups, members, roles, bindings, escalationCatalog(), nil, authz,
		admin.WithRoleBindingValidation(fakeAncestors{}))
}

func addMemberToDelegationGroup(t testing.TB, s *admin.Server) error {
	_, err := s.AddGroupMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.AddGroupMemberRequest{
		GroupId: delegationGroupID,
		Member:  &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: validationPrincipalID},
	})))
	return err
}

func groupBoundToRole() *fakeRoleBindingService {
	return &fakeRoleBindingService{principalBindings: []rbac.RoleBinding{{
		ProjectID: delegationProjectID,
		Principal: rbac.Principal{Type: rbac.PrincipalGroup, ID: delegationGroupID},
		RoleID:    validationRoleID,
	}}}
}

func TestServer_AddGroupMember_CannotJoinAGroupWhosePermissionsTheCallerLacks(t *testing.T) {
	// Arrange: the group is bound to a role carrying deploy and delete; the
	// caller may add members and deploy, but not delete.
	roles := &fakeRoleService{getRole: escalationRole(t)}
	members := &fakeGroupMembershipConnectService{}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.groupmembers.create", "application.deploy")

	// Act
	err := addMemberToDelegationGroup(t, delegationGroupServer(groupBoundToRole(), roles, members, authz))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v (%v), want PermissionDenied", connect.CodeOf(err), err)
	}
	if err == nil || !strings.Contains(err.Error(), "application.delete") {
		t.Fatalf("the error should name the permission the caller lacks, got %v", err)
	}
	if members.gotAddGroupID != "" {
		t.Fatalf("the member must not be added")
	}
}

func TestServer_AddGroupMember_AllowsAGroupWhosePermissionsTheCallerHolds(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{getRole: escalationRole(t)}
	members := &fakeGroupMembershipConnectService{}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.groupmembers.create", "application.deploy", "application.delete")

	// Act
	err := addMemberToDelegationGroup(t, delegationGroupServer(groupBoundToRole(), roles, members, authz))

	// Assert
	if err != nil {
		t.Fatalf("AddGroupMember: %v", err)
	}
	if members.gotAddGroupID != delegationGroupID {
		t.Fatalf("the member was not added")
	}
}

func TestServer_AddGroupMember_AllowsAGroupWithNoRoles(t *testing.T) {
	// Arrange
	members := &fakeGroupMembershipConnectService{}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.groupmembers.create")

	// Act
	err := addMemberToDelegationGroup(t, delegationGroupServer(&fakeRoleBindingService{}, &fakeRoleService{}, members, authz))

	// Assert
	if err != nil {
		t.Fatalf("AddGroupMember: %v", err)
	}
}
