package authz

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeAuthzService struct {
	gotProjectID      string
	gotPrincipal      rbac.Principal
	gotPrincipals     []rbac.Principal
	gotPermissionKey  string
	gotPermissionKeys []string

	checkPermissionResult              bool
	checkPermissionReason              DenyReason
	checkPermissionServiceID           string
	checkPermissionsResult             map[string]bool
	checkPermissionForPrincipalsResult map[string]bool
	listEffectiveResult                []string
	err                                error

	revokedClientID string
	revokedErr      error
}

func (f *fakeAuthzService) ClientRevoked(_ context.Context, _ rbac.Principal, clientID string) (bool, error) {
	return clientID != "" && clientID == f.revokedClientID, f.revokedErr
}

func (f *fakeAuthzService) CheckPermissionDecision(ctx context.Context, projectID string, principal rbac.Principal, permissionKey string) (Decision, error) {
	f.gotProjectID, f.gotPrincipal, f.gotPermissionKey = projectID, principal, permissionKey
	if f.err != nil {
		return Decision{}, f.err
	}
	return Decision{Allowed: f.checkPermissionResult, Reason: f.checkPermissionReason, ServiceID: f.checkPermissionServiceID}, nil
}

func (f *fakeAuthzService) CheckPermissions(ctx context.Context, projectID string, principal rbac.Principal, permissionKeys []string) (map[string]bool, error) {
	f.gotProjectID, f.gotPrincipal, f.gotPermissionKeys = projectID, principal, permissionKeys
	if f.err != nil {
		return nil, f.err
	}
	return f.checkPermissionsResult, nil
}

func (f *fakeAuthzService) CheckPermissionForPrincipals(ctx context.Context, projectID string, principals []rbac.Principal, permissionKey string) (map[string]bool, error) {
	f.gotProjectID, f.gotPrincipals, f.gotPermissionKey = projectID, principals, permissionKey
	if f.err != nil {
		return nil, f.err
	}
	return f.checkPermissionForPrincipalsResult, nil
}

func (f *fakeAuthzService) ListEffectivePermissions(ctx context.Context, projectID string, principal rbac.Principal) ([]string, []string, error) {
	f.gotProjectID, f.gotPrincipal = projectID, principal
	if f.err != nil {
		return nil, nil, f.err
	}
	return f.listEffectiveResult, []string{"kv.stores.create"}, nil
}

func TestGRPCServer_CheckPermission_TranslatesTheDenyReason(t *testing.T) {
	tests := []struct {
		name    string
		allowed bool
		reason  DenyReason
		want    iamv1.DenyReason
	}{
		{"allowed carries no reason", true, DenyReasonNone, iamv1.DenyReason_DENY_REASON_UNSPECIFIED},
		{"permission denied", false, DenyReasonPermissionDenied, iamv1.DenyReason_DENY_REASON_PERMISSION_DENIED},
		{"service not enabled", false, DenyReasonServiceNotEnabled, iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s := NewGRPCServer(&fakeAuthzService{checkPermissionResult: tc.allowed, checkPermissionReason: tc.reason})

			// Act
			resp, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionRequest{
				ProjectId:     "project-a",
				Principal:     &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "alice"},
				PermissionKey: "storage.buckets.create",
			}))

			// Assert
			if err != nil {
				t.Fatalf("CheckPermission: %v", err)
			}
			if resp.GetAllowed() != tc.allowed || resp.GetDenyReason() != tc.want {
				t.Errorf("got allowed=%v reason=%v, want allowed=%v reason=%v", resp.GetAllowed(), resp.GetDenyReason(), tc.allowed, tc.want)
			}
		})
	}
}

func TestGRPCServer_CheckPermission_TranslatesRequestAndResponse(t *testing.T) {
	svc := &fakeAuthzService{checkPermissionResult: true}
	s := NewGRPCServer(svc)

	resp, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionRequest{
		ProjectId: "proj-1",
		Principal: &iamv1.Principal{
			PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT,
			PrincipalId:   "sa-1",
		},
		PermissionKey: "application.deploy",
	}))
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if !resp.Allowed {
		t.Fatal("resp.Allowed = false, want true")
	}

	want := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa-1"}
	if svc.gotProjectID != "proj-1" {
		t.Errorf("projectID = %q, want %q", svc.gotProjectID, "proj-1")
	}
	if svc.gotPrincipal != want {
		t.Errorf("principal = %+v, want %+v", svc.gotPrincipal, want)
	}
	if svc.gotPermissionKey != "application.deploy" {
		t.Errorf("permissionKey = %q, want %q", svc.gotPermissionKey, "application.deploy")
	}
}

func TestGRPCServer_CheckPermission_PropagatesErrorForFailClosed(t *testing.T) {
	svc := &fakeAuthzService{err: errors.New("boom")}
	s := NewGRPCServer(svc)

	_, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionRequest{
		ProjectId:     "proj-1",
		Principal:     &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u-1"},
		PermissionKey: "application.deploy",
	}))
	if err == nil {
		t.Fatal("expected an error so callers fail closed, got nil")
	}
}

func TestGRPCServer_CheckPermissions_TranslatesBatchRequestAndResponse(t *testing.T) {
	svc := &fakeAuthzService{checkPermissionsResult: map[string]bool{
		"application.deploy": true,
		"application.delete": false,
	}}
	s := NewGRPCServer(svc)

	resp, err := s.CheckPermissions(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionsRequest{
		ProjectId: "proj-1",
		Principal: &iamv1.Principal{
			PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP,
			PrincipalId:   "grp-1",
		},
		PermissionKeys: []string{"application.deploy", "application.delete"},
	}))
	if err != nil {
		t.Fatalf("CheckPermissions: %v", err)
	}
	if !resp.Allowed["application.deploy"] || resp.Allowed["application.delete"] {
		t.Errorf("resp.Allowed = %+v, want {application.deploy:true, application.delete:false}", resp.Allowed)
	}

	want := rbac.Principal{Type: rbac.PrincipalGroup, ID: "grp-1"}
	if svc.gotPrincipal != want {
		t.Errorf("principal = %+v, want %+v", svc.gotPrincipal, want)
	}
	if len(svc.gotPermissionKeys) != 2 {
		t.Errorf("permissionKeys = %v, want 2 entries", svc.gotPermissionKeys)
	}
}

func TestGRPCServer_CheckPermissionForPrincipals_TranslatesRequestAndResponse(t *testing.T) {
	svc := &fakeAuthzService{checkPermissionForPrincipalsResult: map[string]bool{
		"u-1": true,
		"u-2": false,
	}}
	s := NewGRPCServer(svc)

	resp, err := s.CheckPermissionForPrincipals(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionForPrincipalsRequest{
		ProjectId: "proj-1",
		Principals: []*iamv1.Principal{
			{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u-1"},
			{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, PrincipalId: "u-2"},
		},
		PermissionKey: "application.deploy",
	}))
	if err != nil {
		t.Fatalf("CheckPermissionForPrincipals: %v", err)
	}
	if !resp.Allowed["u-1"] || resp.Allowed["u-2"] {
		t.Errorf("resp.Allowed = %+v, want {u-1:true, u-2:false}", resp.Allowed)
	}

	want := []rbac.Principal{
		{Type: rbac.PrincipalUser, ID: "u-1"},
		{Type: rbac.PrincipalServiceAccount, ID: "u-2"},
	}
	if len(svc.gotPrincipals) != len(want) || svc.gotPrincipals[0] != want[0] || svc.gotPrincipals[1] != want[1] {
		t.Errorf("principals = %+v, want %+v", svc.gotPrincipals, want)
	}
	if svc.gotPermissionKey != "application.deploy" {
		t.Errorf("permissionKey = %q, want %q", svc.gotPermissionKey, "application.deploy")
	}
}

func TestGRPCServer_CheckPermissionForPrincipals_PropagatesErrorForFailClosed(t *testing.T) {
	svc := &fakeAuthzService{err: errors.New("boom")}
	s := NewGRPCServer(svc)

	_, err := s.CheckPermissionForPrincipals(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionForPrincipalsRequest{
		ProjectId:     "proj-1",
		Principals:    []*iamv1.Principal{{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u-1"}},
		PermissionKey: "application.deploy",
	}))
	if err == nil {
		t.Fatal("expected an error so callers fail closed, got nil")
	}
}

func TestGRPCServer_ListEffectivePermissions_TranslatesRequestAndResponse(t *testing.T) {
	svc := &fakeAuthzService{listEffectiveResult: []string{"application.deploy", "application.view"}}
	s := NewGRPCServer(svc)

	resp, err := s.ListEffectivePermissions(connecttest.WithRequest(t, context.Background(), &iamv1.ListEffectivePermissionsRequest{
		ProjectId: "proj-1",
		Principal: &iamv1.Principal{
			PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER,
			PrincipalId:   "u-1",
		},
	}))
	if err != nil {
		t.Fatalf("ListEffectivePermissions: %v", err)
	}
	if len(resp.PermissionKeys) != 2 {
		t.Errorf("PermissionKeys = %v, want 2 entries", resp.PermissionKeys)
	}
	if len(resp.ServiceDisabledPermissionKeys) != 1 {
		t.Errorf("ServiceDisabledPermissionKeys = %v, want 1 entry", resp.ServiceDisabledPermissionKeys)
	}

	want := rbac.Principal{Type: rbac.PrincipalUser, ID: "u-1"}
	if svc.gotPrincipal != want {
		t.Errorf("principal = %+v, want %+v", svc.gotPrincipal, want)
	}
}

// TestIamAuthzService_exposesOnlyPermissionChecks guards ADR-0049 step 2: the
// platform-level status (Operator / trusted system service) travels in the
// access token claims, so IamAuthzService must not offer a per-principal
// IsOperator / IsTrustedSystemService lookup any more - only the tenant RBAC
// checks remain.
func TestIamAuthzService_exposesOnlyPermissionChecks(t *testing.T) {
	// Arrange
	want := map[string]bool{
		"CheckPermission":              true,
		"CheckPermissions":             true,
		"CheckPermissionForPrincipals": true,
		"ListEffectivePermissions":     true,
	}

	// Act
	got := map[string]bool{}
	for _, m := range iamv1.IamAuthzService_ServiceDesc.Methods {
		got[m.MethodName] = true
	}

	// Assert
	for name := range got {
		if !want[name] {
			t.Errorf("IamAuthzService still exposes %q, want only %v", name, want)
		}
	}
	for name := range want {
		if !got[name] {
			t.Errorf("IamAuthzService lost %q", name)
		}
	}
}

func TestGRPCServer_DefaultsUnspecifiedPrincipalTypeToUser(t *testing.T) {
	// Mirrors services/iam/nodeagent/server.go's principalTypeFromProto: an
	// unrecognized/unspecified wire value must not panic or silently match
	// every principal type, so it maps to the same PrincipalUser default
	// nodeagent uses.
	svc := &fakeAuthzService{checkPermissionResult: false}
	s := NewGRPCServer(svc)

	_, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionRequest{
		ProjectId:     "proj-1",
		Principal:     &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_UNSPECIFIED, PrincipalId: "x"},
		PermissionKey: "application.deploy",
	}))
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if svc.gotPrincipal.Type != rbac.PrincipalUser {
		t.Errorf("principal.Type = %v, want PrincipalUser default", svc.gotPrincipal.Type)
	}
}

func TestGRPCServer_CheckPermission_returnsTheServiceIDOfAServiceNotEnabledDenial(t *testing.T) {
	// Arrange
	s := NewGRPCServer(&fakeAuthzService{checkPermissionReason: DenyReasonServiceNotEnabled, checkPermissionServiceID: "workloadobs"})

	// Act
	resp, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionRequest{
		ProjectId:     "project-a",
		Principal:     &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "alice"},
		PermissionKey: "workloadobs.logs.read",
	}))

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if resp.GetServiceId() != "workloadobs" {
		t.Errorf("ServiceId = %q, want workloadobs", resp.GetServiceId())
	}
}

// A key no catalog has is the caller's mistake: answering Unknown counts it as
// an IAM server error and pages for it.
func TestGRPCServer_answersInvalidArgumentForAnUnknownPermissionKey(t *testing.T) {
	_, unknownKey := rbac.Catalog{}.Allows(rbac.PermissionSet{}, "nosuch.things.get")
	srv := NewGRPCServer(&fakeAuthzService{err: fmt.Errorf("authz: check permission: %w", unknownKey)})
	ctx := context.Background()

	_, checkOne := srv.CheckPermission(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionRequest{}))
	_, checkMany := srv.CheckPermissions(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionsRequest{}))
	_, checkPrincipals := srv.CheckPermissionForPrincipals(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionForPrincipalsRequest{}))

	for name, err := range map[string]error{"CheckPermission": checkOne, "CheckPermissions": checkMany, "CheckPermissionForPrincipals": checkPrincipals} {
		if got := status.Code(err); got != codes.InvalidArgument {
			t.Errorf("%s: code = %v, want InvalidArgument (err %v)", name, got, err)
		}
	}
}

// workload-auth passes an MCP token's client; a removed one is denied (ADR-0169).
func TestGRPCServer_CheckPermission_deniesARemovedMCPClient(t *testing.T) {
	s := NewGRPCServer(&fakeAuthzService{checkPermissionResult: true, revokedClientID: "c-1"})

	resp, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionRequest{ClientId: "c-1"}))

	if err != nil || resp.GetAllowed() || resp.GetDenyReason() != iamv1.DenyReason_DENY_REASON_PERMISSION_DENIED {
		t.Fatalf("CheckPermission = %v, %v; want a permission denial", resp, err)
	}
	resp, err = s.CheckPermission(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionRequest{ClientId: "c-2"}))
	if err != nil || !resp.GetAllowed() {
		t.Fatalf("another client: CheckPermission = %v, %v; want allowed", resp, err)
	}
}

func TestGRPCServer_CheckPermission_failsWhenRemovedClientsCannotBeRead(t *testing.T) {
	s := NewGRPCServer(&fakeAuthzService{checkPermissionResult: true, revokedErr: errors.New("database down")})

	if _, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionRequest{ClientId: "c-1"})); err == nil {
		t.Fatal("CheckPermission succeeded; want an error")
	}
}
