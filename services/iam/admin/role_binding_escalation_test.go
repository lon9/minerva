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

// escalationCatalog is a two-permission catalog; escalationRole carries both.
func escalationCatalog() *fakePermissionCatalogReader {
	return &fakePermissionCatalogReader{entries: []rbac.CatalogEntry{
		{PermissionKey: "application.deploy", BitIndex: 0},
		{PermissionKey: "application.delete", BitIndex: 1},
	}}
}

func escalationRole(t *testing.T) repo.Role {
	t.Helper()
	catalog, err := rbac.NewCatalog(escalationCatalog().entries)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	perms, err := catalog.ToPermissionSet([]string{"application.deploy", "application.delete"})
	if err != nil {
		t.Fatalf("permission set: %v", err)
	}
	return repo.Role{ID: validationRoleID, Type: "predefined", Name: "both", Permissions: perms}
}

func escalationServer(t *testing.T, authz *authztest.FakePermissionChecker, bindings *fakeRoleBindingService) *admin.Server {
	t.Helper()
	users := &fakeUserService{users: map[string]repo.User{validationPrincipalID: {ID: validationPrincipalID}}}
	return admin.NewServer(users, nil, nil, nil, &fakeRoleService{getRole: escalationRole(t)}, bindings,
		escalationCatalog(), nil, authz, admin.WithRoleBindingValidation(fakeAncestors{}))
}

func bindEscalationRole(t testing.TB, s *admin.Server) error {
	_, err := s.CreateRoleBinding(connecttest.WithRequest(t, context.Background(), roleBindingRequestFor(iamv1.PrincipalType_PRINCIPAL_TYPE_USER, validationPrincipalID, validationRoleID)))
	return err
}

func TestServer_CreateRoleBinding_CannotGrantAPermissionTheCallerLacks(t *testing.T) {
	// Arrange: the caller may create bindings and deploy, but not delete
	bindings := &fakeRoleBindingService{createID: "binding-1"}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.rolebindings.create", "application.deploy")

	// Act
	err := bindEscalationRole(t, escalationServer(t, authz, bindings))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v (%v), want PermissionDenied", connect.CodeOf(err), err)
	}
	if err == nil || !strings.Contains(err.Error(), "application.delete") {
		t.Fatalf("the error should name the permission the caller lacks, got %v", err)
	}
	if bindings.gotCreateArg.RoleID != "" {
		t.Fatalf("an escalating binding must not be created, got %+v", bindings.gotCreateArg)
	}
}

func TestServer_CreateRoleBinding_AllowsGrantingARoleWhoseEveryPermissionTheCallerHolds(t *testing.T) {
	// Arrange
	bindings := &fakeRoleBindingService{createID: "binding-1"}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.rolebindings.create", "application.deploy", "application.delete")

	// Act
	err := bindEscalationRole(t, escalationServer(t, authz, bindings))

	// Assert
	if err != nil {
		t.Fatalf("CreateRoleBinding: %v", err)
	}
	if bindings.gotCreateArg.RoleID != validationRoleID {
		t.Fatalf("binding not created: %+v", bindings.gotCreateArg)
	}
}

func TestServer_CreateRoleBinding_TreatsAServiceNotEnabledDenialAsHeld(t *testing.T) {
	// Arrange: a project that has not enabled "application" denies every one of
	// its permissions, even to its admin. Holding the permission is what counts,
	// otherwise no admin could bind a role that spans a disabled service.
	bindings := &fakeRoleBindingService{createID: "binding-1"}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.rolebindings.create")
	authz.DenyReasons = map[string]iamv1.DenyReason{
		"application.deploy": iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED,
		"application.delete": iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED,
	}

	// Act
	err := bindEscalationRole(t, escalationServer(t, authz, bindings))

	// Assert
	if err != nil {
		t.Fatalf("CreateRoleBinding: %v", err)
	}
}

func TestServer_CreateRoleBinding_FailsClosedWhenTheCallersPermissionsCannotBeChecked(t *testing.T) {
	// Arrange: creating bindings is allowed, but the caller's permissions
	// cannot be read
	bindings := &fakeRoleBindingService{createID: "binding-1"}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.rolebindings.create")
	authz.ListErr = context.DeadlineExceeded

	// Act
	err := bindEscalationRole(t, escalationServer(t, authz, bindings))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v (%v), want PermissionDenied", connect.CodeOf(err), err)
	}
	if bindings.gotCreateArg.RoleID != "" {
		t.Fatalf("no binding may be created, got %+v", bindings.gotCreateArg)
	}
}

// The check costs the same however many permissions the role carries.
func TestServer_CreateRoleBinding_ReadsTheCallersPermissionsOnce(t *testing.T) {
	bindings := &fakeRoleBindingService{createID: "binding-1"}
	authz := authztest.NewAllowOnlyPermissionChecker("iam.rolebindings.create", "application.deploy", "application.delete")

	err := bindEscalationRole(t, escalationServer(t, authz, bindings))

	if err != nil {
		t.Fatalf("CreateRoleBinding: %v", err)
	}
	if authz.ListCalls != 1 || authz.Calls != 1 {
		t.Fatalf("ListEffectivePermissions = %d, CheckPermission = %d, want 1 and 1 (the RPC's own guard)", authz.ListCalls, authz.Calls)
	}
}
