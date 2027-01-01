package iam_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockAuthzServer struct {
	iamv1.UnimplementedIamAuthzServiceServer
	checkPermission          func(context.Context, *iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error)
	checkPermissions         func(context.Context, *iamv1.CheckPermissionsRequest) (*iamv1.CheckPermissionsResponse, error)
	listEffectivePermissions func(context.Context, *iamv1.ListEffectivePermissionsRequest) (*iamv1.ListEffectivePermissionsResponse, error)
}

func (m *mockAuthzServer) CheckPermission(ctx context.Context, req *iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
	return m.checkPermission(ctx, req)
}

func (m *mockAuthzServer) CheckPermissions(ctx context.Context, req *iamv1.CheckPermissionsRequest) (*iamv1.CheckPermissionsResponse, error) {
	return m.checkPermissions(ctx, req)
}

func (m *mockAuthzServer) ListEffectivePermissions(ctx context.Context, req *iamv1.ListEffectivePermissionsRequest) (*iamv1.ListEffectivePermissionsResponse, error) {
	return m.listEffectivePermissions(ctx, req)
}

func TestCheckPermission_SendsProjectIDPrincipalAndPermissionKeyReturnsAllowed(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CheckPermissionRequest
	mock := &mockAuthzServer{
		checkPermission: func(_ context.Context, req *iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			gotReq = req
			return &iamv1.CheckPermissionResponse{Allowed: true}, nil
		},
	}
	client := newTestClient(t, nil, mock)
	principal := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u1"}

	// Act
	allowed, err := client.CheckPermission(context.Background(), "p1", principal, "application.deploy")

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if !allowed {
		t.Error("CheckPermission() = false, want true")
	}
	if gotReq.ProjectId != "p1" || gotReq.Principal.PrincipalId != "u1" || gotReq.PermissionKey != "application.deploy" {
		t.Errorf("server received %+v, want ProjectId=p1 Principal.PrincipalId=u1 PermissionKey=application.deploy", gotReq)
	}
}

func TestCheckPermission_PropagatesServerError(t *testing.T) {
	// Arrange
	mock := &mockAuthzServer{
		checkPermission: func(context.Context, *iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return nil, status.Error(codes.Unavailable, "authz cache down")
		},
	}
	client := newTestClient(t, nil, mock)
	principal := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u1"}

	// Act
	_, err := client.CheckPermission(context.Background(), "p1", principal, "application.deploy")

	// Assert
	if status.Code(err) != codes.Unavailable {
		t.Errorf("status.Code(err) = %v, want Unavailable", status.Code(err))
	}
}

func TestCheckPermissions_SendsPermissionKeysReturnsMap(t *testing.T) {
	// Arrange
	var gotReq *iamv1.CheckPermissionsRequest
	mock := &mockAuthzServer{
		checkPermissions: func(_ context.Context, req *iamv1.CheckPermissionsRequest) (*iamv1.CheckPermissionsResponse, error) {
			gotReq = req
			return &iamv1.CheckPermissionsResponse{Allowed: map[string]bool{"application.deploy": true, "application.delete": false}}, nil
		},
	}
	client := newTestClient(t, nil, mock)
	principal := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u1"}
	keys := []string{"application.deploy", "application.delete"}

	// Act
	got, err := client.CheckPermissions(context.Background(), "p1", principal, keys)

	// Assert
	if err != nil {
		t.Fatalf("CheckPermissions: %v", err)
	}
	if len(gotReq.PermissionKeys) != 2 {
		t.Errorf("server received PermissionKeys = %v, want %v", gotReq.PermissionKeys, keys)
	}
	if !got["application.deploy"] || got["application.delete"] {
		t.Errorf("CheckPermissions() = %v, want application.deploy=true application.delete=false", got)
	}
}

func TestCheckPermissions_PropagatesServerError(t *testing.T) {
	// Arrange
	mock := &mockAuthzServer{
		checkPermissions: func(context.Context, *iamv1.CheckPermissionsRequest) (*iamv1.CheckPermissionsResponse, error) {
			return nil, status.Error(codes.Unavailable, "authz cache down")
		},
	}
	client := newTestClient(t, nil, mock)
	principal := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u1"}

	// Act
	_, err := client.CheckPermissions(context.Background(), "p1", principal, []string{"application.deploy"})

	// Assert
	if status.Code(err) != codes.Unavailable {
		t.Errorf("status.Code(err) = %v, want Unavailable", status.Code(err))
	}
}

func TestListEffectivePermissions_PropagatesServerError(t *testing.T) {
	// Arrange
	mock := &mockAuthzServer{
		listEffectivePermissions: func(context.Context, *iamv1.ListEffectivePermissionsRequest) (*iamv1.ListEffectivePermissionsResponse, error) {
			return nil, status.Error(codes.Unavailable, "authz cache down")
		},
	}
	client := newTestClient(t, nil, mock)
	principal := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u1"}

	// Act
	_, err := client.ListEffectivePermissions(context.Background(), "p1", principal)

	// Assert
	if status.Code(err) != codes.Unavailable {
		t.Errorf("status.Code(err) = %v, want Unavailable", status.Code(err))
	}
}

func TestListEffectivePermissions_SendsProjectIDAndPrincipalReturnsKeys(t *testing.T) {
	// Arrange
	var gotReq *iamv1.ListEffectivePermissionsRequest
	mock := &mockAuthzServer{
		listEffectivePermissions: func(_ context.Context, req *iamv1.ListEffectivePermissionsRequest) (*iamv1.ListEffectivePermissionsResponse, error) {
			gotReq = req
			return &iamv1.ListEffectivePermissionsResponse{PermissionKeys: []string{"application.view", "application.deploy"}}, nil
		},
	}
	client := newTestClient(t, nil, mock)
	principal := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u1"}

	// Act
	got, err := client.ListEffectivePermissions(context.Background(), "p1", principal)

	// Assert
	if err != nil {
		t.Fatalf("ListEffectivePermissions: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.Principal.PrincipalId != "u1" {
		t.Errorf("server received %+v, want ProjectId=p1 Principal.PrincipalId=u1", gotReq)
	}
	if want := []string{"application.view", "application.deploy"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("ListEffectivePermissions() = %v, want %v", got, want)
	}
}
