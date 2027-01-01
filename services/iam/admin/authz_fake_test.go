package admin_test

import (
	"github.com/lon9/minerva/pkg/authztest"
)

// fakePermissionChecker is an in-memory double for the subset of
// *pkg/authz.Client (IamAuthzServiceClient.CheckPermission) admin.Server's
// requirePermission needs. Mirrors services/project's fakePermissionChecker
// exactly (pkg/authztest.FakePermissionChecker).
type fakePermissionChecker = authztest.FakePermissionChecker

var (
	newAllowAllPermissionChecker = authztest.NewAllowAllPermissionChecker
	newDenyAllPermissionChecker  = authztest.NewDenyAllPermissionChecker
)
