package project_test

import (
	"context"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/services/project"
)

// fakePermissionChecker is an in-memory double for the subset of
// *pkg/authz.Client (IamAuthzServiceClient.CheckPermission) project.Server's
// requirePermission needs. Mirrors services/iam/admin's
// fakePermissionChecker exactly (pkg/authztest.FakePermissionChecker).
type fakePermissionChecker = authztest.FakePermissionChecker

var (
	newAllowAllPermissionChecker = authztest.NewAllowAllPermissionChecker
	newDenyAllPermissionChecker  = authztest.NewDenyAllPermissionChecker
)

// fakeServiceEnablementService is an in-memory double for the subset of
// *project.ServiceEnablementService the Connect handler needs for the
// EnableService/DisableService/ListEnabledServices RPCs (ADR-0030). It is
// unexercised by tests that only cover Project/Environment RPCs, so a
// zero-value instance is always a safe placeholder.
type fakeServiceEnablementService struct {
	enableResult projectrepo.ServiceEnablement
	enableErr    error
	disableErr   error
	listResult   []projectrepo.ServiceEnablement
	listErr      error
	// listCalls counts ListEnabledServices calls.
	listCalls int

	availableResult   []project.AvailableService
	availableErr      error
	availableAlwaysOn []string
}

func (f *fakeServiceEnablementService) EnableService(_ context.Context, _, _, _ string) (projectrepo.ServiceEnablement, error) {
	return f.enableResult, f.enableErr
}

func (f *fakeServiceEnablementService) DisableService(_ context.Context, _, _ string) error {
	return f.disableErr
}

func (f *fakeServiceEnablementService) ListEnabledServices(_ context.Context, _ string) ([]projectrepo.ServiceEnablement, error) {
	f.listCalls++
	return f.listResult, f.listErr
}

func (f *fakeServiceEnablementService) ListAvailableServices(context.Context) ([]project.AvailableService, []string, error) {
	return f.availableResult, f.availableAlwaysOn, f.availableErr
}

var newAllowOnly = authztest.NewAllowOnlyPermissionChecker
