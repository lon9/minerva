package admin_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

func TestPlatformServer_GrantRoleToProjectAgent_BindsTheProjectsOwnAgent(t *testing.T) {
	// Arrange
	catalog, _, bindings, groups, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-x-id", "roles/x"))
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToProjectAgentRequest{ProjectId: "proj-1", RoleName: "roles/x"}, "sa-cluster-b")

	// Act
	resp, err := s.GrantRoleToProjectAgent(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("GrantRoleToProjectAgent: %v", err)
	}
	if catalog.gotGetRoleByNameArg != "roles/x" {
		t.Fatalf("looked up role %q, want roles/x", catalog.gotGetRoleByNameArg)
	}
	if groups.gotEnsureService != "" {
		t.Fatalf("a service group was ensured (%q); the grantee is the Project agent", groups.gotEnsureService)
	}
	want := rbac.RoleBinding{ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: "proj-1"}, RoleID: "role-x-id"}
	if bindings.gotCreateArg != want {
		t.Fatalf("Create called with %+v, want %+v", bindings.gotCreateArg, want)
	}
	if resp.GetRoleBindingId() != "binding-1" || resp.GetPrincipal().GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_PROJECT_AGENT {
		t.Fatalf("resp = %+v, want binding-1 for the Project agent", resp)
	}
}

func TestPlatformServer_GrantRoleToProjectAgent_DeniesARoleTheServiceDidNotDeclare(t *testing.T) {
	// Arrange
	_, _, bindings, _, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-y-id", "roles/y"))
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToProjectAgentRequest{ProjectId: "proj-1", RoleName: "roles/y"}, "sa-cluster-b")

	// Act
	_, err := s.GrantRoleToProjectAgent(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want PermissionDenied", err)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("Create called with %+v for an undeclared role", bindings.gotCreateArg)
	}
}

func TestPlatformServer_GrantRoleToProjectAgent_DeniesABasicRoleEvenWhenDeclared(t *testing.T) {
	// Arrange
	_, trusted, bindings, _, s := serviceGroupGrantFixture(repo.Role{ID: "admin-id", Type: "basic", Name: "strategos", Permissions: rbac.NewPermissionSet().WithBit(0)})
	trusted.grantableRoles["orchestrator"] = []string{"strategos"}
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToProjectAgentRequest{ProjectId: "proj-1", RoleName: "strategos"}, "sa-cluster-b")

	// Act
	_, err := s.GrantRoleToProjectAgent(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want PermissionDenied", err)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("Create called with %+v for a basic role", bindings.gotCreateArg)
	}
}

func TestPlatformServer_GrantRoleToProjectAgent_DeniesARoleWithNoPermissionsYet(t *testing.T) {
	// Arrange: declared and predefined, but the catalog was never registered
	_, _, bindings, _, s := serviceGroupGrantFixture(repo.Role{ID: "role-x-id", Type: "predefined", Name: "roles/x"})
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToProjectAgentRequest{ProjectId: "proj-1", RoleName: "roles/x"}, "sa-cluster-b")

	// Act
	_, err := s.GrantRoleToProjectAgent(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want FailedPrecondition", err)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("Create called with %+v", bindings.gotCreateArg)
	}
}

func TestPlatformServer_GrantRoleToProjectAgent_RejectsEmptyProjectOrRole(t *testing.T) {
	for name, msg := range map[string]*iamv1.GrantRoleToProjectAgentRequest{
		"empty project": {RoleName: "roles/x"},
		"empty role":    {ProjectId: "proj-1"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			_, _, bindings, _, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-x-id", "roles/x"))
			req := withTrustedServiceCallerHeaders(msg, "sa-cluster-b")

			// Act
			_, err := s.GrantRoleToProjectAgent(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("err = %v, want InvalidArgument", err)
			}
			if bindings.gotCreateArg != (rbac.RoleBinding{}) {
				t.Fatalf("Create called with %+v", bindings.gotCreateArg)
			}
		})
	}
}

func TestPlatformServer_GrantRoleToProjectAgent_DeniesAnUntrustedCaller(t *testing.T) {
	// Arrange
	_, _, bindings, _, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-x-id", "roles/x"))
	req := withServiceAccountCallerHeaders(&iamv1.GrantRoleToProjectAgentRequest{ProjectId: "proj-1", RoleName: "roles/x"}, "sa-9")

	// Act
	_, err := s.GrantRoleToProjectAgent(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want PermissionDenied", err)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("Create called with %+v", bindings.gotCreateArg)
	}
}
