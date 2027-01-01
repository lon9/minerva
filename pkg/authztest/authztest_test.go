package authztest_test

import (
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/authztest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

func TestNewAllowAllPermissionCheckerAllows(t *testing.T) {
	f := authztest.NewAllowAllPermissionChecker()

	resp, err := f.CheckPermission(t.Context(), &iamv1.CheckPermissionRequest{
		ProjectId:     "proj-1",
		Principal:     &iamv1.Principal{PrincipalId: "user-1"},
		PermissionKey: "project.read",
	})

	if err != nil {
		t.Fatalf("CheckPermission() error = %v, want nil", err)
	}
	if !resp.GetAllowed() {
		t.Errorf("Allowed = false, want true")
	}
	if f.GotProjectID != "proj-1" {
		t.Errorf("GotProjectID = %q, want %q", f.GotProjectID, "proj-1")
	}
	if f.GotPermissionKey != "project.read" {
		t.Errorf("GotPermissionKey = %q, want %q", f.GotPermissionKey, "project.read")
	}
	if f.GotPrincipal.GetPrincipalId() != "user-1" {
		t.Errorf("GotPrincipal.Id = %q, want %q", f.GotPrincipal.GetPrincipalId(), "user-1")
	}
	if f.Calls != 1 {
		t.Errorf("Calls = %d, want 1", f.Calls)
	}
}

func TestNewDenyAllPermissionCheckerDenies(t *testing.T) {
	f := authztest.NewDenyAllPermissionChecker()

	resp, err := f.CheckPermission(t.Context(), &iamv1.CheckPermissionRequest{})

	if err != nil {
		t.Fatalf("CheckPermission() error = %v, want nil", err)
	}
	if resp.GetAllowed() {
		t.Errorf("Allowed = true, want false")
	}
}

func TestCheckPermissionReturnsErrInsteadOfAllowedOrDenied(t *testing.T) {
	wantErr := errors.New("iam authz unreachable")
	f := &authztest.FakePermissionChecker{Err: wantErr}

	resp, err := f.CheckPermission(t.Context(), &iamv1.CheckPermissionRequest{})

	if !errors.Is(err, wantErr) {
		t.Fatalf("CheckPermission() error = %v, want %v", err, wantErr)
	}
	if resp != nil {
		t.Errorf("resp = %v, want nil", resp)
	}
	if f.Calls != 1 {
		t.Errorf("Calls = %d, want 1 (err short-circuits after recording the call)", f.Calls)
	}
}

func TestFakeRoleGranterRecordsTheGrantAndReturnsErrWhenSet(t *testing.T) {
	f := &authztest.FakeRoleGranter{}

	if _, err := f.GrantRoleToServiceGroup(t.Context(), &iamv1.GrantRoleToServiceGroupRequest{ProjectId: "p1", RoleName: "r1"}); err != nil {
		t.Fatalf("GrantRoleToServiceGroup() error = %v, want nil", err)
	}
	if f.Calls != 1 || f.GotProjectID != "p1" || f.GotRole != "r1" {
		t.Errorf("recorded calls=%d project=%q role=%q, want 1/p1/r1", f.Calls, f.GotProjectID, f.GotRole)
	}

	wantErr := errors.New("iam down")
	f.Err = wantErr
	if _, err := f.GrantRoleToServiceGroup(t.Context(), &iamv1.GrantRoleToServiceGroupRequest{}); !errors.Is(err, wantErr) {
		t.Errorf("error = %v, want %v", err, wantErr)
	}
}
