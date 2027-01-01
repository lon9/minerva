package svcoperator_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/svcoperator"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeGranter struct {
	gotProjectIDs []string
	gotRoles      []string
	errByRole     map[string]error
}

func (f *fakeGranter) GrantRoleToServiceGroup(_ context.Context, in *iamv1.GrantRoleToServiceGroupRequest, _ ...grpc.CallOption) (*iamv1.RoleBinding, error) {
	f.gotProjectIDs = append(f.gotProjectIDs, in.GetProjectId())
	f.gotRoles = append(f.gotRoles, in.GetRoleName())
	if err := f.errByRole[in.GetRoleName()]; err != nil {
		return nil, err
	}
	return &iamv1.RoleBinding{RoleBindingId: "rb-1", ProjectId: in.GetProjectId()}, nil
}

func TestGrantRolesToServiceGroup_GrantsEachRoleOnTheProject(t *testing.T) {
	// Arrange
	granter := &fakeGranter{}

	// Act
	err := svcoperator.GrantRolesToServiceGroup(context.Background(), granter, "build", "proj-1", "role-a", "role-b")

	// Assert
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if !reflect.DeepEqual(granter.gotRoles, []string{"role-a", "role-b"}) || !reflect.DeepEqual(granter.gotProjectIDs, []string{"proj-1", "proj-1"}) {
		t.Errorf("granter saw roles %v on projects %v, want role-a and role-b on proj-1", granter.gotRoles, granter.gotProjectIDs)
	}
}

func TestGrantRolesToServiceGroup_IsIdempotentWhenAlreadyGranted(t *testing.T) {
	// Arrange
	granter := &fakeGranter{errByRole: map[string]error{"role-a": status.Error(codes.AlreadyExists, "exists")}}

	// Act
	err := svcoperator.GrantRolesToServiceGroup(context.Background(), granter, "build", "proj-1", "role-a", "role-b")

	// Assert
	if err != nil {
		t.Fatalf("grant: %v, want AlreadyExists to count as success and the next role to still be granted", err)
	}
	if len(granter.gotRoles) != 2 {
		t.Errorf("granter saw roles %v, want both", granter.gotRoles)
	}
}

func TestGrantRolesToServiceGroup_FailsWhenIAMFailsAndStopsAtTheFailedRole(t *testing.T) {
	// Arrange
	granter := &fakeGranter{errByRole: map[string]error{"role-a": errors.New("iam down")}}

	// Act
	err := svcoperator.GrantRolesToServiceGroup(context.Background(), granter, "build", "proj-1", "role-a", "role-b")

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal (err: %v)", connect.CodeOf(err), err)
	}
	if len(granter.gotRoles) != 1 {
		t.Errorf("granter saw roles %v, want only the failed one", granter.gotRoles)
	}
}

func TestGrantRolesToServiceGroup_RejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	granter := &fakeGranter{}

	// Act
	err := svcoperator.GrantRolesToServiceGroup(context.Background(), granter, "build", "", "role-a")

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument (err: %v)", connect.CodeOf(err), err)
	}
	if len(granter.gotRoles) != 0 {
		t.Errorf("granter called for an empty project: %v", granter.gotRoles)
	}
}

func TestGrantRolesToServiceGroup_WithoutAGranterFailsExplicitly(t *testing.T) {
	// Act
	err := svcoperator.GrantRolesToServiceGroup(context.Background(), nil, "build", "proj-1", "role-a")

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal so a misconfigured instance stays diagnosable (err: %v)", connect.CodeOf(err), err)
	}
}

type fakeAgentGranter struct {
	gotRoles      []string
	gotProjectIDs []string
	errByRole     map[string]error
}

func (f *fakeAgentGranter) GrantRoleToProjectAgent(_ context.Context, in *iamv1.GrantRoleToProjectAgentRequest, _ ...grpc.CallOption) (*iamv1.RoleBinding, error) {
	f.gotRoles = append(f.gotRoles, in.GetRoleName())
	f.gotProjectIDs = append(f.gotProjectIDs, in.GetProjectId())
	if err := f.errByRole[in.GetRoleName()]; err != nil {
		return nil, err
	}
	return &iamv1.RoleBinding{RoleBindingId: "rb-1", ProjectId: in.GetProjectId()}, nil
}

func TestGrantRolesToProjectAgent_GrantsEachRoleOnTheProject(t *testing.T) {
	// Arrange
	granter := &fakeAgentGranter{}

	// Act
	err := svcoperator.GrantRolesToProjectAgent(context.Background(), granter, "registry", "proj-1", "role-a", "role-b")

	// Assert
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if !reflect.DeepEqual(granter.gotRoles, []string{"role-a", "role-b"}) || !reflect.DeepEqual(granter.gotProjectIDs, []string{"proj-1", "proj-1"}) {
		t.Errorf("granter saw roles %v on projects %v", granter.gotRoles, granter.gotProjectIDs)
	}
}

func TestGrantRolesToProjectAgent_IsIdempotentWhenAlreadyGranted(t *testing.T) {
	// Arrange
	granter := &fakeAgentGranter{errByRole: map[string]error{"role-a": status.Error(codes.AlreadyExists, "exists")}}

	// Act
	err := svcoperator.GrantRolesToProjectAgent(context.Background(), granter, "registry", "proj-1", "role-a", "role-b")

	// Assert
	if err != nil || len(granter.gotRoles) != 2 {
		t.Fatalf("err = %v, roles = %v, want success with both roles tried", err, granter.gotRoles)
	}
}

func TestGrantRolesToProjectAgent_FailsWhenIAMFailsAndStopsAtTheFailedRole(t *testing.T) {
	// Arrange
	granter := &fakeAgentGranter{errByRole: map[string]error{"role-a": errors.New("iam down")}}

	// Act
	err := svcoperator.GrantRolesToProjectAgent(context.Background(), granter, "registry", "proj-1", "role-a", "role-b")

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal || len(granter.gotRoles) != 1 {
		t.Fatalf("code = %v, roles = %v, want Internal after only the failed role", connect.CodeOf(err), granter.gotRoles)
	}
}

func TestGrantRolesToProjectAgent_RejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	granter := &fakeAgentGranter{}

	// Act
	err := svcoperator.GrantRolesToProjectAgent(context.Background(), granter, "registry", "", "role-a")

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument || len(granter.gotRoles) != 0 {
		t.Fatalf("code = %v, roles = %v, want InvalidArgument and no call", connect.CodeOf(err), granter.gotRoles)
	}
}

func TestGrantRolesToProjectAgent_WithoutAGranterFailsExplicitly(t *testing.T) {
	// Act
	err := svcoperator.GrantRolesToProjectAgent(context.Background(), nil, "registry", "proj-1", "role-a")

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal (err: %v)", connect.CodeOf(err), err)
	}
}
