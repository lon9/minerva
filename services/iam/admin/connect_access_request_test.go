package admin_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// fakeAccessRequestService is an in-memory double for the subset of
// *admin.AccessRequestService the Connect handler needs.
type fakeAccessRequestService struct {
	err error

	gotCreateProjectID string
	gotCreateRequester rbac.Principal
	gotCreateRoleID    string
	gotCreateReason    string
	createResult       repo.ProjectAccessRequest

	getResult repo.ProjectAccessRequest
	gotGetID  string

	gotListProjectID string
	gotListPageSize  int
	gotListPageToken string
	listResult       []repo.ProjectAccessRequest
	listNextToken    string

	gotApproveID      string
	gotApproveDecider string
	approveResult     repo.ProjectAccessRequest

	gotRejectID      string
	gotRejectDecider string
	rejectResult     repo.ProjectAccessRequest

	gotWithdrawID        string
	gotWithdrawRequester string
	withdrawResult       repo.ProjectAccessRequest

	gotListForOperatorsPageSize  int
	gotListForOperatorsPageToken string
	listForOperatorsResult       []repo.ProjectAccessRequest
	listForOperatorsToken        string
}

func (f *fakeAccessRequestService) Create(_ context.Context, projectID string, requester rbac.Principal, roleID, reason string) (repo.ProjectAccessRequest, error) {
	f.gotCreateProjectID, f.gotCreateRequester, f.gotCreateRoleID, f.gotCreateReason = projectID, requester, roleID, reason
	if f.err != nil {
		return repo.ProjectAccessRequest{}, f.err
	}
	return f.createResult, nil
}

func (f *fakeAccessRequestService) Get(_ context.Context, id string) (repo.ProjectAccessRequest, error) {
	f.gotGetID = id
	if f.err != nil {
		return repo.ProjectAccessRequest{}, f.err
	}
	return f.getResult, nil
}

func (f *fakeAccessRequestService) List(_ context.Context, projectID string, pageSize int, pageToken string) ([]repo.ProjectAccessRequest, string, error) {
	f.gotListProjectID, f.gotListPageSize, f.gotListPageToken = projectID, pageSize, pageToken
	if f.err != nil {
		return nil, "", f.err
	}
	return f.listResult, f.listNextToken, nil
}

func (f *fakeAccessRequestService) Approve(_ context.Context, id, deciderID string) (repo.ProjectAccessRequest, error) {
	f.gotApproveID, f.gotApproveDecider = id, deciderID
	if f.err != nil {
		return repo.ProjectAccessRequest{}, f.err
	}
	return f.approveResult, nil
}

func (f *fakeAccessRequestService) Reject(_ context.Context, id, deciderID string) (repo.ProjectAccessRequest, error) {
	f.gotRejectID, f.gotRejectDecider = id, deciderID
	if f.err != nil {
		return repo.ProjectAccessRequest{}, f.err
	}
	return f.rejectResult, nil
}

func (f *fakeAccessRequestService) Withdraw(_ context.Context, id, requesterID string) (repo.ProjectAccessRequest, error) {
	f.gotWithdrawID, f.gotWithdrawRequester = id, requesterID
	if f.err != nil {
		return repo.ProjectAccessRequest{}, f.err
	}
	return f.withdrawResult, nil
}

func (f *fakeAccessRequestService) ListForOperators(_ context.Context, pageSize int, pageToken string) ([]repo.ProjectAccessRequest, string, error) {
	f.gotListForOperatorsPageSize, f.gotListForOperatorsPageToken = pageSize, pageToken
	if f.err != nil {
		return nil, "", f.err
	}
	return f.listForOperatorsResult, f.listForOperatorsToken, nil
}

func newAccessRequestTestServer(requests *fakeAccessRequestService, authz *fakePermissionChecker) *admin.Server {
	return admin.NewServer(nil, nil, nil, nil, nil, nil, nil, requests, authz)
}

func TestServer_ListAccessRequests_TranslatesRequestAndResponseIncludingStatusAndTimestamps(t *testing.T) {
	// Arrange
	decidedAt := time.Unix(6000, 0)
	createdAt := time.Unix(5000, 0)
	deciderID := "owner-1"
	requests := &fakeAccessRequestService{
		listResult: []repo.ProjectAccessRequest{{
			ID: "req-1", ProjectID: "proj-1",
			RequesterPrincipalType: rbac.PrincipalUser, RequesterPrincipalID: "operator-1",
			RequestedRoleID: "role-1", Status: repo.ProjectAccessRequestStatusApproved, Reason: "support ticket #1",
			DecidedBy: &deciderID, DecidedAt: &decidedAt, CreatedAt: createdAt,
		}},
		listNextToken: "next-token",
	}
	authz := newAllowAllPermissionChecker()
	s := newAccessRequestTestServer(requests, authz)

	// Act
	resp, err := s.ListAccessRequests(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListAccessRequestsRequest{ProjectId: "proj-1", PageSize: 10, PageToken: "cur-token"})))

	// Assert
	if err != nil {
		t.Fatalf("ListAccessRequests: %v", err)
	}
	if requests.gotListProjectID != "proj-1" || requests.gotListPageSize != 10 || requests.gotListPageToken != "cur-token" {
		t.Fatalf("List called with project=%q pageSize=%d pageToken=%q, want proj-1/10/cur-token", requests.gotListProjectID, requests.gotListPageSize, requests.gotListPageToken)
	}
	if len(resp.GetAccessRequests()) != 1 || resp.GetNextPageToken() != "next-token" {
		t.Fatalf("resp = %+v, want 1 access request and next_page_token=next-token", resp)
	}
	got := resp.GetAccessRequests()[0]
	if got.GetAccessRequestId() != "req-1" || got.GetStatus() != iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_APPROVED {
		t.Fatalf("accessRequests[0] = %+v, want id=req-1 status=APPROVED", got)
	}
	if got.GetRequester().GetPrincipalId() != "operator-1" || got.GetRequester().GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_USER {
		t.Fatalf("requester = %+v, want operator-1/USER", got.GetRequester())
	}
	if got.GetDecidedBy() != "owner-1" || !got.GetDecideTime().AsTime().Equal(decidedAt) || !got.GetCreateTime().AsTime().Equal(createdAt) {
		t.Fatalf("decided_by/decided_at/created_at = %q/%v/%v, want owner-1/%v/%v", got.GetDecidedBy(), got.GetDecideTime().AsTime(), got.GetCreateTime().AsTime(), decidedAt, createdAt)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionRoleBindingCreate {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionRoleBindingCreate)
	}
}

func TestServer_ListAccessRequests_LeavesDecidedFieldsUnsetForAPendingRequest(t *testing.T) {
	// Arrange: DecidedBy/DecidedAt are nil on a still-pending request (repo
	// layer never populates them until Approve/Reject) - the proto response
	// must reflect "not yet decided" rather than a zero-value timestamp.
	requests := &fakeAccessRequestService{
		listResult: []repo.ProjectAccessRequest{{ID: "req-1", Status: repo.ProjectAccessRequestStatusPending}},
	}
	s := newAccessRequestTestServer(requests, newAllowAllPermissionChecker())

	// Act
	resp, err := s.ListAccessRequests(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListAccessRequestsRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListAccessRequests: %v", err)
	}
	got := resp.GetAccessRequests()[0]
	if got.GetDecidedBy() != "" || got.GetDecideTime() != nil {
		t.Fatalf("decided_by/decided_at = %q/%v, want empty/nil for a pending request", got.GetDecidedBy(), got.GetDecideTime())
	}
}

// ListAccessRequests exposes who is asking for what role on a project, so
// design doc 10.5's "既にRoleBinding管理権限を持つ人" restriction applies to
// viewing the queue, not just deciding it - only a principal who could
// approve a request may see the list at all.
func TestServer_ListAccessRequests_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	requests := &fakeAccessRequestService{listResult: []repo.ProjectAccessRequest{{ID: "req-1"}}}
	s := newAccessRequestTestServer(requests, newDenyAllPermissionChecker())

	// Act
	_, err := s.ListAccessRequests(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListAccessRequestsRequest{ProjectId: "proj-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if requests.gotListProjectID != "" {
		t.Fatalf("expected List not to be called, but project_id was %q", requests.gotListProjectID)
	}
}

func TestServer_ListAccessRequests_RejectsMissingPrincipalHeaderAsUnauthenticated(t *testing.T) {
	// Arrange
	requests := &fakeAccessRequestService{listResult: []repo.ProjectAccessRequest{{ID: "req-1"}}}
	authz := newAllowAllPermissionChecker()
	s := newAccessRequestTestServer(requests, authz)

	// Act
	_, err := s.ListAccessRequests(connecttest.WithRequest(t, context.Background(), &iamv1.ListAccessRequestsRequest{ProjectId: "proj-1"}))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want a connect.Error with CodeUnauthenticated", err)
	}
	if authz.Calls != 0 {
		t.Fatalf("expected CheckPermission not to be called, but it was called %d times", authz.Calls)
	}
}

func TestServer_ApproveAccessRequest_ResolvesDeciderFromForwardAuthHeaderNotRequestField(t *testing.T) {
	// Arrange: ApproveAccessRequestRequest carries no decider field - like
	// CreateAccessRequest's requester, decided_by must come from ForwardAuth
	// headers so a caller can't claim someone else approved it.
	requests := &fakeAccessRequestService{
		getResult:     repo.ProjectAccessRequest{ID: "req-1", ProjectID: "proj-1"},
		approveResult: repo.ProjectAccessRequest{ID: "req-1", Status: repo.ProjectAccessRequestStatusApproved},
	}
	authz := newAllowAllPermissionChecker()
	s := newAccessRequestTestServer(requests, authz)
	req := &iamv1.ApproveAccessRequestRequest{AccessRequestId: "req-1"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "owner-1")

	// Act
	resp, err := s.ApproveAccessRequest(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("ApproveAccessRequest: %v", err)
	}
	if requests.gotApproveID != "req-1" || requests.gotApproveDecider != "owner-1" {
		t.Fatalf("Approve called with id=%q decider=%q, want req-1/owner-1", requests.gotApproveID, requests.gotApproveDecider)
	}
	if resp.GetStatus() != iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_APPROVED {
		t.Fatalf("resp.Status = %v, want APPROVED", resp.GetStatus())
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionRoleBindingCreate {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionRoleBindingCreate)
	}
}

func TestServer_ApproveAccessRequest_RejectsMissingPrincipalHeaderAsUnauthenticated(t *testing.T) {
	// Arrange
	requests := &fakeAccessRequestService{}
	authz := newAllowAllPermissionChecker()
	s := newAccessRequestTestServer(requests, authz)

	// Act
	_, err := s.ApproveAccessRequest(connecttest.WithRequest(t, context.Background(), &iamv1.ApproveAccessRequestRequest{AccessRequestId: "req-1"}))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want a connect.Error with CodeUnauthenticated", err)
	}
	if requests.gotApproveID != "" {
		t.Fatalf("expected Approve not to be called, but id was %q", requests.gotApproveID)
	}
	if authz.Calls != 0 {
		t.Fatalf("expected CheckPermission not to be called, but it was called %d times", authz.Calls)
	}
}

func TestServer_ApproveAccessRequest_MapsNotPendingToConnectCodeFailedPrecondition(t *testing.T) {
	// Arrange: Get (used by the authz guard's project lookup) fails with the
	// same ErrAccessRequestNotPending Approve itself would - the guard must
	// surface it through connectError, still resulting in
	// CodeFailedPrecondition, without ever reaching CheckPermission.
	requests := &fakeAccessRequestService{err: admin.ErrAccessRequestNotPending}
	authz := newAllowAllPermissionChecker()
	s := newAccessRequestTestServer(requests, authz)
	req := &iamv1.ApproveAccessRequestRequest{AccessRequestId: "req-1"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "owner-1")

	// Act
	_, err := s.ApproveAccessRequest(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want a connect.Error with CodeFailedPrecondition", err)
	}
	if authz.Calls != 0 {
		t.Fatalf("expected CheckPermission not to be called, but it was called %d times", authz.Calls)
	}
}

// ApproveAccessRequest internally creates the same role_bindings row
// CreateRoleBinding does (design doc 10.5), so denying it must behave
// exactly like denying CreateRoleBinding: fail-closed and never call
// Approve, or a caller with no RoleBinding authority at all could grant
// themselves (or anyone) a role by going through the access-request queue
// instead of CreateRoleBinding directly.
func TestServer_ApproveAccessRequest_MapsRoleBindingAlreadyExistsToConnectCodeAlreadyExists(t *testing.T) {
	// Arrange: same rationale as the ErrAccessRequestNotPending test above -
	// Get (used by the authz guard's project lookup) fails with the same
	// repo.ErrRoleBindingAlreadyExists Approve itself would when the
	// requester already holds the exact requested role, and the guard must
	// surface it through connectError as CodeAlreadyExists rather than a
	// generic CodeInternal wrapping a raw postgres SQLSTATE message.
	requests := &fakeAccessRequestService{err: repo.ErrRoleBindingAlreadyExists}
	authz := newAllowAllPermissionChecker()
	s := newAccessRequestTestServer(requests, authz)
	req := &iamv1.ApproveAccessRequestRequest{AccessRequestId: "req-1"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "owner-1")

	// Act
	_, err := s.ApproveAccessRequest(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeAlreadyExists {
		t.Fatalf("err = %v, want a connect.Error with CodeAlreadyExists", err)
	}
	if authz.Calls != 0 {
		t.Fatalf("expected CheckPermission not to be called, but it was called %d times", authz.Calls)
	}
}

func TestServer_ApproveAccessRequest_DeniesWhenCheckPermissionDisallowsAndNeverCallsApprove(t *testing.T) {
	// Arrange
	requests := &fakeAccessRequestService{getResult: repo.ProjectAccessRequest{ID: "req-1", ProjectID: "proj-1"}}
	s := newAccessRequestTestServer(requests, newDenyAllPermissionChecker())
	req := &iamv1.ApproveAccessRequestRequest{AccessRequestId: "req-1"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "owner-1")

	// Act
	_, err := s.ApproveAccessRequest(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if requests.gotApproveID != "" {
		t.Fatalf("expected Approve not to be called, but id was %q", requests.gotApproveID)
	}
}

func TestServer_RejectAccessRequest_ResolvesDeciderFromForwardAuthHeaderNotRequestField(t *testing.T) {
	// Arrange
	requests := &fakeAccessRequestService{
		getResult:    repo.ProjectAccessRequest{ID: "req-1", ProjectID: "proj-1"},
		rejectResult: repo.ProjectAccessRequest{ID: "req-1", Status: repo.ProjectAccessRequestStatusRejected},
	}
	authz := newAllowAllPermissionChecker()
	s := newAccessRequestTestServer(requests, authz)
	req := &iamv1.RejectAccessRequestRequest{AccessRequestId: "req-1"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "owner-1")

	// Act
	resp, err := s.RejectAccessRequest(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("RejectAccessRequest: %v", err)
	}
	if requests.gotRejectID != "req-1" || requests.gotRejectDecider != "owner-1" {
		t.Fatalf("Reject called with id=%q decider=%q, want req-1/owner-1", requests.gotRejectID, requests.gotRejectDecider)
	}
	if resp.GetStatus() != iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_REJECTED {
		t.Fatalf("resp.Status = %v, want REJECTED", resp.GetStatus())
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionRoleBindingCreate {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionRoleBindingCreate)
	}
}

func TestServer_RejectAccessRequest_RejectsMissingPrincipalHeaderAsUnauthenticated(t *testing.T) {
	// Arrange
	requests := &fakeAccessRequestService{}
	authz := newAllowAllPermissionChecker()
	s := newAccessRequestTestServer(requests, authz)

	// Act
	_, err := s.RejectAccessRequest(connecttest.WithRequest(t, context.Background(), &iamv1.RejectAccessRequestRequest{AccessRequestId: "req-1"}))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want a connect.Error with CodeUnauthenticated", err)
	}
	if authz.Calls != 0 {
		t.Fatalf("expected CheckPermission not to be called, but it was called %d times", authz.Calls)
	}
}

// Reject, like Approve, requires the target project's RoleBinding authority
// (design doc 10.5) even though it never creates a binding itself - a
// requester without that authority must not be able to silently kill
// someone else's pending request.
func TestServer_RejectAccessRequest_DeniesWhenCheckPermissionDisallowsAndNeverCallsReject(t *testing.T) {
	// Arrange
	requests := &fakeAccessRequestService{getResult: repo.ProjectAccessRequest{ID: "req-1", ProjectID: "proj-1"}}
	s := newAccessRequestTestServer(requests, newDenyAllPermissionChecker())
	req := &iamv1.RejectAccessRequestRequest{AccessRequestId: "req-1"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "owner-1")

	// Act
	_, err := s.RejectAccessRequest(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if requests.gotRejectID != "" {
		t.Fatalf("expected Reject not to be called, but id was %q", requests.gotRejectID)
	}
}
