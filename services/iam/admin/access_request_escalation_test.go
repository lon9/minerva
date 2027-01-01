package admin_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// Approving an access request creates a role binding, so it is bounded by what
// the approver holds, exactly as CreateRoleBinding is (IMP-24).
func approveEscalationRequest(t *testing.T, authz *authztest.FakePermissionChecker) (*fakeAccessRequestService, error) {
	t.Helper()
	requests := &fakeAccessRequestService{
		getResult: repo.ProjectAccessRequest{
			ID: "req-1", ProjectID: "proj-1",
			RequesterPrincipalType: rbac.PrincipalUser, RequesterPrincipalID: validationPrincipalID,
			RequestedRoleID: validationRoleID, Status: repo.ProjectAccessRequestStatusPending,
		},
		approveResult: repo.ProjectAccessRequest{ID: "req-1", Status: repo.ProjectAccessRequestStatusApproved},
	}
	users := &fakeUserService{users: map[string]repo.User{validationPrincipalID: {ID: validationPrincipalID}}}
	s := admin.NewServer(users, nil, nil, nil, &fakeRoleService{getRole: escalationRole(t)}, &fakeRoleBindingService{},
		escalationCatalog(), requests, authz, admin.WithRoleBindingValidation(fakeAncestors{}))
	req := &iamv1.ApproveAccessRequestRequest{AccessRequestId: "req-1"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, validationPrincipalID)
	_, err := s.ApproveAccessRequest(connecttest.WithRequest(t, context.Background(), req))
	return requests, err
}

func TestServer_ApproveAccessRequest_CannotGrantAPermissionTheApproverLacks(t *testing.T) {
	// Arrange: the approver may create bindings and deploy, but not delete
	authz := authztest.NewAllowOnlyPermissionChecker("iam.rolebindings.create", "application.deploy")

	// Act
	requests, err := approveEscalationRequest(t, authz)

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v (%v), want PermissionDenied", connect.CodeOf(err), err)
	}
	if requests.gotApproveID != "" {
		t.Fatalf("an escalating request must not be approved, got %q", requests.gotApproveID)
	}
}

func TestServer_ApproveAccessRequest_AllowsARoleWhoseEveryPermissionTheApproverHolds(t *testing.T) {
	// Arrange
	authz := authztest.NewAllowOnlyPermissionChecker("iam.rolebindings.create", "application.deploy", "application.delete")

	// Act
	requests, err := approveEscalationRequest(t, authz)

	// Assert
	if err != nil {
		t.Fatalf("ApproveAccessRequest: %v", err)
	}
	if requests.gotApproveID != "req-1" {
		t.Fatalf("Approve not called, id = %q", requests.gotApproveID)
	}
}
