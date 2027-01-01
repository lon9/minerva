package admin_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/lon9/minerva/pkg/platformevents/platformeventstest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

type fakeNotificationRecorder = platformeventstest.Recorder

func newNotifiedAccessRequestServer(requests *fakeAccessRequestService, authz *fakePermissionChecker, rec platformevents.Recorder) *admin.Server {
	return admin.NewServer(nil, nil, nil, nil, nil, nil, nil, requests, authz,
		admin.WithNotificationRecorder(rec))
}

func requireOneNotificationEvent(t *testing.T, rec *fakeNotificationRecorder) platformevents.Event {
	t.Helper()
	if len(rec.Events) != 1 {
		t.Fatalf("published %d notification events (%+v), want exactly 1", len(rec.Events), rec.Events)
	}
	return rec.Events[0]
}

func TestServer_ApproveAccessRequest_PublishesPrincipalScopedEventToTheRequester(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	requests := &fakeAccessRequestService{
		getResult: repo.ProjectAccessRequest{ID: "req-1", ProjectID: "proj-1"},
		approveResult: repo.ProjectAccessRequest{
			ID: "req-1", ProjectID: "proj-1", Status: repo.ProjectAccessRequestStatusApproved,
			RequesterPrincipalType: rbac.PrincipalUser, RequesterPrincipalID: "requester-1", RequestedRoleID: "role-1",
		},
	}
	s := newNotifiedAccessRequestServer(requests, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.ApproveAccessRequest(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ApproveAccessRequestRequest{AccessRequestId: "req-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ApproveAccessRequest: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	if got.EventType != "access_request.approved" {
		t.Errorf("EventType = %q, want access_request.approved", got.EventType)
	}
	if got.Scope != platformevents.ScopePrincipal {
		t.Errorf("Scope = %q, want PRINCIPAL", got.Scope)
	}
	if got.Severity != platformevents.SeverityInfo {
		t.Errorf("Severity = %q, want INFO", got.Severity)
	}
	if got.PrincipalID != "requester-1" {
		t.Errorf("PrincipalID = %q, want requester-1 (the requester, not the decider)", got.PrincipalID)
	}
	if got.ProjectID != "" {
		t.Errorf("ProjectID = %q, want empty (PRINCIPAL scope needs no fan-out, no project_id)", got.ProjectID)
	}
}

func TestServer_RejectAccessRequest_PublishesPrincipalScopedEventToTheRequester(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	requests := &fakeAccessRequestService{
		getResult: repo.ProjectAccessRequest{ID: "req-1", ProjectID: "proj-1"},
		rejectResult: repo.ProjectAccessRequest{
			ID: "req-1", ProjectID: "proj-1", Status: repo.ProjectAccessRequestStatusRejected,
			RequesterPrincipalType: rbac.PrincipalServiceAccount, RequesterPrincipalID: "sa-1", RequestedRoleID: "role-1",
		},
	}
	s := newNotifiedAccessRequestServer(requests, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.RejectAccessRequest(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.RejectAccessRequestRequest{AccessRequestId: "req-1"})))

	// Assert
	if err != nil {
		t.Fatalf("RejectAccessRequest: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	if got.EventType != "access_request.rejected" {
		t.Errorf("EventType = %q, want access_request.rejected", got.EventType)
	}
	if got.Scope != platformevents.ScopePrincipal || got.PrincipalID != "sa-1" {
		t.Errorf("Scope/PrincipalID = %q/%q, want PRINCIPAL/sa-1", got.Scope, got.PrincipalID)
	}
	if got.Severity != platformevents.SeverityWarning {
		t.Errorf("Severity = %q, want WARNING", got.Severity)
	}
}

func TestServer_ApproveAccessRequest_PublishesNothingWhenDenied(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	requests := &fakeAccessRequestService{getResult: repo.ProjectAccessRequest{ID: "req-1", ProjectID: "proj-1"}}
	s := newNotifiedAccessRequestServer(requests, newDenyAllPermissionChecker(), rec)

	// Act
	_, err := s.ApproveAccessRequest(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ApproveAccessRequestRequest{AccessRequestId: "req-1"})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("ApproveAccessRequest err = %v, want PermissionDenied", err)
	}
	if len(rec.Events) != 0 {
		t.Errorf("published %+v, want no events for a denied approval", rec.Events)
	}
}

func TestServer_ApproveAccessRequest_PublishesNothingWhenApproveFails(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	requests := &fakeAccessRequestService{err: admin.ErrAccessRequestNotPending}
	s := newNotifiedAccessRequestServer(requests, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.ApproveAccessRequest(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ApproveAccessRequestRequest{AccessRequestId: "req-1"})))

	// Assert
	if err == nil {
		t.Fatal("ApproveAccessRequest succeeded, want the service error")
	}
	if len(rec.Events) != 0 {
		t.Errorf("published %+v, want no events for a failed approval", rec.Events)
	}
}

func newNotifiedRoleBindingServer(bindings *fakeRoleBindingService, authz *fakePermissionChecker, rec platformevents.Recorder) *admin.Server {
	return admin.NewServer(nil, nil, nil, nil, nil, bindings, nil, nil, authz, admin.WithNotificationRecorder(rec))
}

func TestServer_CreateRoleBinding_PublishesPrincipalScopedEventToTheBoundPrincipal(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	bindings := &fakeRoleBindingService{createID: "rb-1"}
	s := newNotifiedRoleBindingServer(bindings, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.CreateRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateRoleBindingRequest{
		ProjectId: "proj-1",
		Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "user-2"},
		RoleId:    "role-1",
	})))

	// Assert
	if err != nil {
		t.Fatalf("CreateRoleBinding: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	if got.EventType != "role_binding.created" || got.Scope != platformevents.ScopePrincipal ||
		got.PrincipalID != "user-2" || got.Severity != platformevents.SeverityInfo {
		t.Errorf("event = %+v, want role_binding.created/PRINCIPAL/user-2/INFO", got)
	}
}

func TestServer_CreateRoleBinding_PublishesNothingForAGroupPrincipal(t *testing.T) {
	// Arrange: PRINCIPAL scope resolves one recipient directly - a GROUP has
	// no single recipient to notify (known limitation, notification_events.go).
	rec := &fakeNotificationRecorder{}
	bindings := &fakeRoleBindingService{createID: "rb-1"}
	s := newNotifiedRoleBindingServer(bindings, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.CreateRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateRoleBindingRequest{
		ProjectId: "proj-1",
		Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP, PrincipalId: "group-1"},
		RoleId:    "role-1",
	})))

	// Assert
	if err != nil {
		t.Fatalf("CreateRoleBinding: %v", err)
	}
	if len(rec.Events) != 0 {
		t.Errorf("published %+v, want no events for a GROUP principal", rec.Events)
	}
}

func TestServer_DeleteRoleBinding_PublishesWarningEventToTheBoundPrincipal(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	bindings := &fakeRoleBindingService{
		getResult: repo.RoleBinding{ID: "rb-1", ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "user-2"}},
	}
	s := newNotifiedRoleBindingServer(bindings, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.DeleteRoleBinding(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteRoleBindingRequest{RoleBindingId: "rb-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteRoleBinding: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	if got.EventType != "role_binding.deleted" || got.Scope != platformevents.ScopePrincipal ||
		got.PrincipalID != "user-2" || got.Severity != platformevents.SeverityWarning {
		t.Errorf("event = %+v, want role_binding.deleted/PRINCIPAL/user-2/WARNING", got)
	}
}

func newNotifiedServiceAccountServer(svc *fakeServiceAccountService, authz *fakePermissionChecker, rec platformevents.Recorder) *admin.Server {
	return admin.NewServer(nil, svc, nil, nil, nil, nil, nil, nil, authz, admin.WithNotificationRecorder(rec))
}

func TestServer_RotateServiceAccountKey_PublishesProjectScopedWarningEvent(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	svc := &fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1"}}
	s := newNotifiedServiceAccountServer(svc, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.RotateServiceAccountKey(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.RotateServiceAccountKeyRequest{ServiceAccountId: "sa-1"})))

	// Assert
	if err != nil {
		t.Fatalf("RotateServiceAccountKey: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	if got.EventType != "service_account.key_rotated" || got.Scope != platformevents.ScopeProject ||
		got.ProjectID != "proj-1" || got.Severity != platformevents.SeverityWarning {
		t.Errorf("event = %+v, want service_account.key_rotated/PROJECT/proj-1/WARNING", got)
	}
}

func TestServer_DeleteServiceAccount_PublishesProjectScopedWarningEvent(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	svc := &fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1"}}
	s := newNotifiedServiceAccountServer(svc, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.DeleteServiceAccount(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteServiceAccountRequest{ServiceAccountId: "sa-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteServiceAccount: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	if got.EventType != "service_account.deleted" || got.Scope != platformevents.ScopeProject ||
		got.ProjectID != "proj-1" || got.Severity != platformevents.SeverityWarning {
		t.Errorf("event = %+v, want service_account.deleted/PROJECT/proj-1/WARNING", got)
	}
}

func newNotifiedPlatformServer(accessRequests *fakeAccessRequestService, operators *fakePlatformOperatorGuard, rec platformevents.Recorder) *admin.PlatformServer {
	return admin.NewPlatformServer(nil, nil, &fakePlatformAccounts{}, nil, platformTestPlaceholderProjectID,
		accessRequests, operators, &fakePlatformTrustedSystemServices{}, &fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{},
		admin.WithPlatformNotificationRecorder(rec))
}

func TestPlatformServer_CreateAccessRequest_PublishesProjectScopedInfoEvent(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	requests := &fakeAccessRequestService{createResult: repo.ProjectAccessRequest{ID: "req-1", ProjectID: "proj-1"}}
	s := newNotifiedPlatformServer(requests, &fakePlatformOperatorGuard{}, rec)

	// Act
	_, err := s.CreateAccessRequest(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.CreateAccessRequestRequest{ProjectId: "proj-1", RequestedRoleId: "role-1"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateAccessRequest: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	if got.EventType != "access_request.created" || got.Scope != platformevents.ScopeProject ||
		got.ProjectID != "proj-1" || got.Severity != platformevents.SeverityInfo {
		t.Errorf("event = %+v, want access_request.created/PROJECT/proj-1/INFO", got)
	}
}

func TestPlatformServer_GrantOperator_PublishesPrincipalScopedWarningEvent(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	s := newNotifiedPlatformServer(&fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, rec)

	// Act
	_, err := s.GrantOperator(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.GrantOperatorRequest{UserId: "user-3"})))

	// Assert
	if err != nil {
		t.Fatalf("GrantOperator: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	if got.EventType != "operator.granted" || got.Scope != platformevents.ScopePrincipal ||
		got.PrincipalID != "user-3" || got.Severity != platformevents.SeverityWarning {
		t.Errorf("event = %+v, want operator.granted/PRINCIPAL/user-3/WARNING", got)
	}
}

func TestPlatformServer_RevokeOperator_PublishesPrincipalScopedWarningEvent(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	s := newNotifiedPlatformServer(&fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, rec)

	// Act
	_, err := s.RevokeOperator(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.RevokeOperatorRequest{UserId: "user-3"})))

	// Assert
	if err != nil {
		t.Fatalf("RevokeOperator: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	if got.EventType != "operator.revoked" || got.Scope != platformevents.ScopePrincipal ||
		got.PrincipalID != "user-3" || got.Severity != platformevents.SeverityWarning {
		t.Errorf("event = %+v, want operator.revoked/PRINCIPAL/user-3/WARNING", got)
	}
}

func TestNewServer_WithoutNotificationRecorderStillServesAccessRequests(t *testing.T) {
	// Arrange: no option, as in every existing caller and test.
	requests := &fakeAccessRequestService{
		getResult:     repo.ProjectAccessRequest{ID: "req-1", ProjectID: "proj-1"},
		approveResult: repo.ProjectAccessRequest{ID: "req-1", Status: repo.ProjectAccessRequestStatusApproved},
	}
	s := newAccessRequestTestServer(requests, newAllowAllPermissionChecker())

	// Act
	_, err := s.ApproveAccessRequest(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ApproveAccessRequestRequest{AccessRequestId: "req-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ApproveAccessRequest without a notification recorder: %v", err)
	}
}
