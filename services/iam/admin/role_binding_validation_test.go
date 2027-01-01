package admin_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

const (
	validationProjectB     = "473ce995-4359-4004-86ee-92ee5faa3442"
	validationProjectA     = "c0ccabc2-20b2-487f-98b5-e043cffbfbd7"
	validationPrincipalID  = "afa226c4-04ca-4bd3-b3fe-00d5cda493ab"
	validationRoleID       = "5e7239f3-247e-4230-aa55-4b6291fa0652"
	validationUnknownID    = "11111111-2222-3333-4444-555555555555"
	validationCustomRoleID = "9c2d6f0e-7a41-4f55-8f3a-0b6f1d7c2a10"
)

// validatingServer wires a Server whose role-binding targets are validated,
// with the principal/role lookups answered by the given fakes.
func validatingServer(users *fakeUserService, sas *fakeServiceAccountService, groups *fakeGroupService, roles *fakeRoleService, bindings *fakeRoleBindingService) *admin.Server {
	return admin.NewServer(users, sas, groups, nil, roles, bindings, &fakePermissionCatalogReader{}, nil, newAllowAllPermissionChecker(), admin.WithRoleBindingValidation(fakeAncestors{}))
}

func roleBindingRequestFor(principalType iamv1.PrincipalType, principalID, roleID string) *iamv1.CreateRoleBindingRequest {
	return withCallerHeaders(&iamv1.CreateRoleBindingRequest{
		ProjectId: validationProjectB,
		Principal: &iamv1.Principal{PrincipalType: principalType, PrincipalId: principalID},
		RoleId:    roleID,
	})
}

func TestServer_CreateRoleBinding_RejectsATargetThatIsNotAValidExistingPrincipalOrScopedRole(t *testing.T) {
	predefined := repo.Role{ID: validationRoleID, Type: "predefined"}
	cases := []struct {
		name          string
		principalType iamv1.PrincipalType
		principalID   string
		roleID        string
		users         *fakeUserService
		sas           *fakeServiceAccountService
		groups        *fakeGroupService
		roles         *fakeRoleService
		want          connect.Code
	}{
		{
			name:          "a principal id that is not a UUID is invalid, not an internal error",
			principalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, principalID: "not-a-uuid", roleID: validationRoleID,
			users: &fakeUserService{}, sas: &fakeServiceAccountService{}, groups: &fakeGroupService{}, roles: &fakeRoleService{getRole: predefined},
			want: connect.CodeInvalidArgument,
		},
		{
			name:          "a role id that is not a UUID is invalid",
			principalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, principalID: validationPrincipalID, roleID: "role-1",
			users: &fakeUserService{}, sas: &fakeServiceAccountService{}, groups: &fakeGroupService{}, roles: &fakeRoleService{getRole: predefined},
			want: connect.CodeInvalidArgument,
		},
		{
			name:          "a user that does not exist is not found",
			principalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, principalID: validationUnknownID, roleID: validationRoleID,
			users: &fakeUserService{}, sas: &fakeServiceAccountService{}, groups: &fakeGroupService{}, roles: &fakeRoleService{getRole: predefined},
			want: connect.CodeNotFound,
		},
		{
			name:          "a service account that does not exist is not found",
			principalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, principalID: validationUnknownID, roleID: validationRoleID,
			users: &fakeUserService{}, sas: &fakeServiceAccountService{err: repo.ErrNotFound}, groups: &fakeGroupService{}, roles: &fakeRoleService{getRole: predefined},
			want: connect.CodeNotFound,
		},
		{
			name:          "a group that does not exist is not found",
			principalType: iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP, principalID: validationUnknownID, roleID: validationRoleID,
			users: &fakeUserService{}, sas: &fakeServiceAccountService{}, groups: &fakeGroupService{err: repo.ErrNotFound}, roles: &fakeRoleService{getRole: predefined},
			want: connect.CodeNotFound,
		},
		{
			name:          "a role that does not exist is not found",
			principalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, principalID: validationPrincipalID, roleID: validationUnknownID,
			users: &fakeUserService{}, sas: &fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: validationPrincipalID}}, groups: &fakeGroupService{}, roles: &fakeRoleService{err: repo.ErrNotFound},
			want: connect.CodeNotFound,
		},
		{
			name:          "a custom role of another project cannot be bound here",
			principalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, principalID: validationPrincipalID, roleID: validationCustomRoleID,
			users: &fakeUserService{}, sas: &fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: validationPrincipalID}}, groups: &fakeGroupService{},
			roles: &fakeRoleService{getRole: repo.Role{ID: validationCustomRoleID, Type: "custom", ProjectID: new(validationProjectA)}},
			want:  connect.CodeInvalidArgument,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			bindings := &fakeRoleBindingService{createID: "binding-1"}
			s := validatingServer(tc.users, tc.sas, tc.groups, tc.roles, bindings)

			// Act
			_, err := s.CreateRoleBinding(connecttest.WithRequest(t, context.Background(), roleBindingRequestFor(tc.principalType, tc.principalID, tc.roleID)))

			// Assert
			if got := connect.CodeOf(err); got != tc.want {
				t.Fatalf("code = %v (%v), want %v", got, err, tc.want)
			}
			if bindings.gotCreateArg.RoleID != "" {
				t.Fatalf("a rejected binding must not be created, got %+v", bindings.gotCreateArg)
			}
		})
	}
}

func TestServer_CreateRoleBinding_AcceptsAnExistingPrincipalOfAnotherProjectAndAScopedRole(t *testing.T) {
	cases := []struct {
		name          string
		principalType iamv1.PrincipalType
		roleID        string
		role          repo.Role
	}{
		{"service account of another project with a predefined role", iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, validationRoleID, repo.Role{ID: validationRoleID, Type: "predefined"}},
		{"group of another project with a basic role", iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP, validationRoleID, repo.Role{ID: validationRoleID, Type: "basic"}},
		{"project agent of another project with a predefined role (image sharing)", iamv1.PrincipalType_PRINCIPAL_TYPE_PROJECT_AGENT, validationRoleID, repo.Role{ID: validationRoleID, Type: "predefined"}},
		{"user with a custom role of this very project", iamv1.PrincipalType_PRINCIPAL_TYPE_USER, validationCustomRoleID, repo.Role{ID: validationCustomRoleID, Type: "custom", ProjectID: new(validationProjectB)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange: every principal exists; its owning project (A) differs from the binding's (B)
			bindings := &fakeRoleBindingService{createID: "binding-1"}
			s := validatingServer(
				&fakeUserService{users: map[string]repo.User{validationPrincipalID: {ID: validationPrincipalID}}},
				&fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: validationPrincipalID, ProjectID: validationProjectA}},
				&fakeGroupService{getGroup: repo.Group{ID: validationPrincipalID, ProjectID: validationProjectA}},
				&fakeRoleService{getRole: tc.role}, bindings)

			// Act
			_, err := s.CreateRoleBinding(connecttest.WithRequest(t, context.Background(), roleBindingRequestFor(tc.principalType, validationPrincipalID, tc.roleID)))

			// Assert
			if err != nil {
				t.Fatalf("CreateRoleBinding: %v", err)
			}
			if bindings.gotCreateArg.RoleID != tc.roleID {
				t.Fatalf("binding not created: %+v", bindings.gotCreateArg)
			}
		})
	}
}
