package admin_test

import (
	"context"
	"errors"
	"testing"

	connect "connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/connecttest"
	"github.com/lon9/minerva/pkg/managedlabel"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

func wantCode(t *testing.T, err error, code connect.Code) {
	t.Helper()
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != code {
		t.Fatalf("err = %v, want %v", err, code)
	}
}

var consoleLabels = map[string]string{managedlabel.Key: "console"}

func TestServer_CreateServiceAccount_KeepsTheManagerLabel(t *testing.T) {
	svc := &fakeServiceAccountService{createAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1", Name: "app", Labels: consoleLabels}}
	s := newServiceAccountTestServer(svc, newAllowAllPermissionChecker())

	resp, err := s.CreateServiceAccount(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateServiceAccountRequest{
		ProjectId: "proj-1", Name: "app", SkipClientCredentials: true, Labels: consoleLabels,
	})))

	if err != nil {
		t.Fatalf("CreateServiceAccount: %v", err)
	}
	if svc.gotCreateLabels[managedlabel.Key] != "console" || resp.GetServiceAccount().GetLabels()[managedlabel.Key] != "console" {
		t.Fatalf("stored %v, returned %v", svc.gotCreateLabels, resp.GetServiceAccount().GetLabels())
	}
}

func TestServer_CreateServiceAccount_RefusesLabels(t *testing.T) {
	for name, req := range map[string]*iamv1.CreateServiceAccountRequest{
		"an unknown key":            {ProjectId: "proj-1", Name: "app", SkipClientCredentials: true, Labels: map[string]string{"team": "a"}},
		"with a client credentials": {ProjectId: "proj-1", Name: "app", Labels: consoleLabels},
	} {
		t.Run(name, func(t *testing.T) {
			svc := &fakeServiceAccountService{}
			s := newServiceAccountTestServer(svc, newAllowAllPermissionChecker())

			_, err := s.CreateServiceAccount(connecttest.WithRequest(t, context.Background(), withCallerHeaders(req)))

			wantCode(t, err, connect.CodeInvalidArgument)
			if svc.gotCreateProj != "" || svc.gotCreateWithoutCredsProj != "" {
				t.Fatal("nothing must be created")
			}
		})
	}
}

func TestServer_CreateServiceAccount_DeniesBeforeReadingTheLabels(t *testing.T) {
	s := newServiceAccountTestServer(&fakeServiceAccountService{}, newDenyAllPermissionChecker())

	_, err := s.CreateServiceAccount(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateServiceAccountRequest{
		ProjectId: "proj-1", Name: "app", Labels: map[string]string{"team": "a"},
	})))

	wantCode(t, err, connect.CodePermissionDenied)
}

func TestServer_CreateCustomRole_KeepsTheManagerLabel(t *testing.T) {
	roles := &fakeRoleService{createRole: repo.Role{ID: "role-1", Type: "custom", ProjectID: new("proj-1"), Name: "r", Labels: consoleLabels}}
	s := newRoleTestServer(roles, rolePermissionCatalog(), newAllowAllPermissionChecker())

	resp, err := s.CreateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateCustomRoleRequest{
		ProjectId: "proj-1", Name: "r", PermissionKeys: []string{"application.deploy"}, Labels: consoleLabels,
	})))

	if err != nil {
		t.Fatalf("CreateCustomRole: %v", err)
	}
	if roles.gotCreateLabels[managedlabel.Key] != "console" || resp.GetLabels()[managedlabel.Key] != "console" {
		t.Fatalf("stored %v, returned %v", roles.gotCreateLabels, resp.GetLabels())
	}
}

func TestServer_CreateCustomRole_RefusesAnUnknownLabel(t *testing.T) {
	roles := &fakeRoleService{}
	s := newRoleTestServer(roles, rolePermissionCatalog(), newAllowAllPermissionChecker())

	_, err := s.CreateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateCustomRoleRequest{
		ProjectId: "proj-1", Name: "r", PermissionKeys: []string{"application.deploy"}, Labels: map[string]string{"team": "a"},
	})))

	wantCode(t, err, connect.CodeInvalidArgument)
	if roles.gotCreateProj != "" {
		t.Fatal("nothing must be created")
	}
}
