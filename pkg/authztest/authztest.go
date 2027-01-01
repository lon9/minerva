// Package authztest holds test doubles shared by the services that call
// *pkg/authz.Client for permission checks.
package authztest

import (
	"cmp"
	"context"
	"slices"

	"google.golang.org/grpc"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// FakePermissionChecker is an in-memory double for the subset of
// *pkg/authz.Client (IamAuthzServiceClient.CheckPermission) that a
// requirePermission guard needs. It defaults to allowing every call so
// existing "translates request/response" tests don't each need to opt in
// explicitly; tests exercising the authz guard itself set Allowed to false
// or Err to a non-nil value.
type FakePermissionChecker struct {
	Allowed bool
	Err     error
	// AllowedKeys, when non-nil, narrows Allowed to just these permission
	// keys: every other key is denied. Use NewAllowOnlyPermissionChecker.
	AllowedKeys map[string]bool
	// DenyReasons gives the DenyReason returned when a key is denied.
	DenyReasons map[string]iamv1.DenyReason
	// ErrForKey makes the call for that permission key fail with the error.
	ErrForKey map[string]error

	GotProjectID     string
	GotPrincipal     *iamv1.Principal
	GotPermissionKey string
	Calls            int

	// Catalog lists the keys an allow-all checker holds: a list cannot be
	// made from "everything" (ListEffectivePermissions).
	Catalog []string
	// ListErr makes ListEffectivePermissions fail.
	ListErr   error
	ListCalls int
}

// NewAllowAllPermissionChecker returns a FakePermissionChecker that allows
// every call.
func NewAllowAllPermissionChecker() *FakePermissionChecker {
	return &FakePermissionChecker{Allowed: true}
}

// NewDenyAllPermissionChecker returns a FakePermissionChecker that denies
// every call.
func NewDenyAllPermissionChecker() *FakePermissionChecker {
	return &FakePermissionChecker{Allowed: false}
}

// NewAllowOnlyPermissionChecker returns a FakePermissionChecker that allows
// the given permission keys and denies every other one, for tests proving that
// holding one permission does not carry another.
func NewAllowOnlyPermissionChecker(keys ...string) *FakePermissionChecker {
	allowed := make(map[string]bool, len(keys))
	for _, k := range keys {
		allowed[k] = true
	}
	return &FakePermissionChecker{Allowed: true, AllowedKeys: allowed}
}

// CheckPermission implements the CheckPermission method requirePermission
// calls on its IamAuthzServiceClient.
func (f *FakePermissionChecker) CheckPermission(_ context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	f.Calls++
	f.GotProjectID = in.GetProjectId()
	f.GotPrincipal = in.GetPrincipal()
	f.GotPermissionKey = in.GetPermissionKey()
	if f.Err != nil {
		return nil, f.Err
	}
	if err := f.ErrForKey[in.GetPermissionKey()]; err != nil {
		return nil, err
	}
	allowed := f.Allowed
	if f.AllowedKeys != nil {
		allowed = allowed && f.AllowedKeys[in.GetPermissionKey()]
	}
	resp := &iamv1.CheckPermissionResponse{Allowed: allowed}
	if !allowed {
		resp.DenyReason = f.DenyReasons[in.GetPermissionKey()]
	}
	return resp, nil
}

// ListEffectivePermissions reports the same decisions CheckPermission gives,
// as the two lists IAM Authz resolves.
func (f *FakePermissionChecker) ListEffectivePermissions(_ context.Context, in *iamv1.ListEffectivePermissionsRequest, _ ...grpc.CallOption) (*iamv1.ListEffectivePermissionsResponse, error) {
	f.ListCalls++
	f.GotProjectID = in.GetProjectId()
	f.GotPrincipal = in.GetPrincipal()
	if err := cmp.Or(f.Err, f.ListErr); err != nil {
		return nil, err
	}
	resp := &iamv1.ListEffectivePermissionsResponse{}
	if f.Allowed {
		if f.AllowedKeys == nil {
			resp.PermissionKeys = slices.Clone(f.Catalog)
		}
		for key, ok := range f.AllowedKeys {
			if ok {
				resp.PermissionKeys = append(resp.PermissionKeys, key)
			}
		}
	}
	for key, reason := range f.DenyReasons {
		if reason == iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED {
			resp.ServiceDisabledPermissionKeys = append(resp.ServiceDisabledPermissionKeys, key)
		}
	}
	return resp, nil
}

// FakeRoleGranter records the GrantRoleToServiceGroup self-grant a service
// operator asks IAM for when a project enables it. Err, when set, is returned
// instead of a binding.
type FakeRoleGranter struct {
	GotProjectID string
	GotRole      string
	// GotRoles lists every role asked for, in order; GotRole is the last.
	GotRoles []string
	Calls    int
	Err      error
}

func (f *FakeRoleGranter) GrantRoleToServiceGroup(_ context.Context, in *iamv1.GrantRoleToServiceGroupRequest, _ ...grpc.CallOption) (*iamv1.RoleBinding, error) {
	f.Calls++
	f.GotProjectID = in.GetProjectId()
	f.GotRole = in.GetRoleName()
	f.GotRoles = append(f.GotRoles, in.GetRoleName())
	if f.Err != nil {
		return nil, f.Err
	}
	return &iamv1.RoleBinding{RoleBindingId: "rb-1", ProjectId: in.GetProjectId()}, nil
}
