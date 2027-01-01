package admin_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/connecttest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

const testServiceAccountID = "6f1c2a9e-4b7d-4c1e-9a35-0d8e2f4b6c71"

// effectiveChecker answers ListEffectivePermissions on top of a permission
// checker fake.
type effectiveChecker struct {
	*fakePermissionChecker
	got  *iamv1.ListEffectivePermissionsRequest
	resp *iamv1.ListEffectivePermissionsResponse
}

func (c *effectiveChecker) ListEffectivePermissions(_ context.Context, in *iamv1.ListEffectivePermissionsRequest, _ ...grpc.CallOption) (*iamv1.ListEffectivePermissionsResponse, error) {
	c.got = in
	return c.resp, nil
}

func listServiceAccountPermissions(t *testing.T, authz *effectiveChecker, serviceAccountID string) (*iamv1.ListServiceAccountPermissionsResponse, error) {
	t.Helper()
	s := admin.NewServer(nil, nil, nil, nil, nil, &fakeRoleBindingService{}, nil, nil, authz)
	return s.ListServiceAccountPermissions(connecttest.WithRequest(t, context.Background(), withCallerHeaders(
		&iamv1.ListServiceAccountPermissionsRequest{ProjectId: "proj-1", ServiceAccountId: serviceAccountID})))
}

func TestServer_ListServiceAccountPermissions_DeniesWithoutRoleBindingRead(t *testing.T) {
	authz := &effectiveChecker{fakePermissionChecker: newDenyAllPermissionChecker()}

	_, err := listServiceAccountPermissions(t, authz, testServiceAccountID)

	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want CodePermissionDenied", err)
	}
	if authz.got != nil {
		t.Fatalf("the permissions were read for a caller who was denied: %v", authz.got)
	}
	if authz.GotPermissionKey != admin.PermissionRoleBindingRead || authz.GotProjectID != "proj-1" {
		t.Fatalf("checked %q in %q", authz.GotPermissionKey, authz.GotProjectID)
	}
}

func TestServer_ListServiceAccountPermissions_AsksForAServiceAccountAndReturnsBothLists(t *testing.T) {
	authz := &effectiveChecker{
		fakePermissionChecker: newAllowAllPermissionChecker(),
		resp: &iamv1.ListEffectivePermissionsResponse{
			PermissionKeys:                []string{"project.tasks.create"},
			ServiceDisabledPermissionKeys: []string{"kv.stores.create"},
		},
	}

	resp, err := listServiceAccountPermissions(t, authz, testServiceAccountID)

	if err != nil {
		t.Fatalf("ListServiceAccountPermissions: %v", err)
	}
	if p := authz.got.GetPrincipal(); p.GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT || p.GetPrincipalId() != testServiceAccountID || authz.got.GetProjectId() != "proj-1" {
		t.Fatalf("asked for %v", authz.got)
	}
	if len(resp.GetPermissionKeys()) != 1 || len(resp.GetServiceDisabledPermissionKeys()) != 1 {
		t.Fatalf("resp = %v", resp)
	}
}

func TestServer_ListServiceAccountPermissions_RejectsAMalformedID(t *testing.T) {
	authz := &effectiveChecker{fakePermissionChecker: newAllowAllPermissionChecker()}

	_, err := listServiceAccountPermissions(t, authz, "not-a-uuid")

	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want CodeInvalidArgument", err)
	}
}

// RoleBindings are matched by the exact id string, so another spelling of the
// same UUID would silently drop the direct ones.
func TestServer_ListServiceAccountPermissions_AsksWithTheCanonicalID(t *testing.T) {
	authz := &effectiveChecker{fakePermissionChecker: newAllowAllPermissionChecker(), resp: &iamv1.ListEffectivePermissionsResponse{}}

	_, err := listServiceAccountPermissions(t, authz, strings.ToUpper(testServiceAccountID))

	if err != nil {
		t.Fatalf("ListServiceAccountPermissions: %v", err)
	}
	if got := authz.got.GetPrincipal().GetPrincipalId(); got != testServiceAccountID {
		t.Fatalf("asked for %q, want %q", got, testServiceAccountID)
	}
}
