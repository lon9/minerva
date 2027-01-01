package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeAccessRequestStore is an in-memory double for the subset of
// *repo.ProjectAccessRequestRepository admin.AccessRequestService needs.
type fakeAccessRequestStore struct {
	createID  string
	createErr error
	gotCreate repo.ProjectAccessRequest

	byID    map[string]repo.ProjectAccessRequest
	getErr  error
	gotGets []string

	approveErr   error
	gotApproveID string
	gotDeciderID string

	rejectErr   error
	gotRejectID string

	listResult  []repo.ProjectAccessRequest
	listToken   string
	listErr     error
	gotListCall fakeAccessRequestListCall

	withdrawErr            error
	gotWithdrawID          string
	gotWithdrawRequesterID string
	gotOperatorListCall    fakeAccessRequestListCall
}

type fakeAccessRequestListCall struct {
	projectID string
	pageSize  int
	pageToken string
}

func (f *fakeAccessRequestStore) Create(_ context.Context, req repo.ProjectAccessRequest) (string, error) {
	f.gotCreate = req
	if f.createErr != nil {
		return "", f.createErr
	}
	return f.createID, nil
}

func (f *fakeAccessRequestStore) GetByID(_ context.Context, id string) (repo.ProjectAccessRequest, error) {
	f.gotGets = append(f.gotGets, id)
	if f.getErr != nil {
		return repo.ProjectAccessRequest{}, f.getErr
	}
	req, ok := f.byID[id]
	if !ok {
		return repo.ProjectAccessRequest{}, repo.ErrNotFound
	}
	return req, nil
}

func (f *fakeAccessRequestStore) Approve(_ context.Context, id, deciderID string) error {
	f.gotApproveID = id
	f.gotDeciderID = deciderID
	return f.approveErr
}

func (f *fakeAccessRequestStore) Reject(_ context.Context, id, deciderID string) error {
	f.gotRejectID = id
	f.gotDeciderID = deciderID
	return f.rejectErr
}

func (f *fakeAccessRequestStore) ListByProject(_ context.Context, projectID string, pageSize int, pageToken string) ([]repo.ProjectAccessRequest, string, error) {
	f.gotListCall = fakeAccessRequestListCall{projectID: projectID, pageSize: pageSize, pageToken: pageToken}
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	return f.listResult, f.listToken, nil
}

func (f *fakeAccessRequestStore) Withdraw(_ context.Context, id, requesterID string) error {
	f.gotWithdrawID, f.gotWithdrawRequesterID = id, requesterID
	return f.withdrawErr
}

func (f *fakeAccessRequestStore) ListByOperatorRequester(_ context.Context, pageSize int, pageToken string) ([]repo.ProjectAccessRequest, string, error) {
	f.gotOperatorListCall = fakeAccessRequestListCall{pageSize: pageSize, pageToken: pageToken}
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	return f.listResult, f.listToken, nil
}

func TestAccessRequestService_CreateStoresRequesterFromArgumentAndReturnsCreatedRow(t *testing.T) {
	// Arrange
	created := repo.ProjectAccessRequest{
		ID: "req-1", ProjectID: "proj-1",
		RequesterPrincipalType: rbac.PrincipalUser, RequesterPrincipalID: "alice",
		RequestedRoleID: "role-1", Status: repo.ProjectAccessRequestStatusPending, Reason: "support ticket #1",
	}
	store := &fakeAccessRequestStore{createID: "req-1", byID: map[string]repo.ProjectAccessRequest{"req-1": created}}
	bindings := &fakeRoleBindingWriter{}
	svc := admin.NewAccessRequestService(store, bindings)

	// Act
	got, err := svc.Create(context.Background(), "proj-1", rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}, "role-1", "support ticket #1")

	// Assert
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if store.gotCreate.ProjectID != "proj-1" || store.gotCreate.RequesterPrincipalID != "alice" || store.gotCreate.RequestedRoleID != "role-1" || store.gotCreate.Reason != "support ticket #1" {
		t.Fatalf("unexpected repo.Create argument: %+v", store.gotCreate)
	}
	if got != created {
		t.Fatalf("got %+v, want %+v", got, created)
	}
}

func TestAccessRequestService_CreatePropagatesRepositoryError(t *testing.T) {
	// Arrange
	wantErr := errors.New("insert failed")
	store := &fakeAccessRequestStore{createErr: wantErr}
	svc := admin.NewAccessRequestService(store, &fakeRoleBindingWriter{})

	// Act
	_, err := svc.Create(context.Background(), "proj-1", rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}, "role-1", "")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestAccessRequestService_ListPassesThroughAndClampsPageSize(t *testing.T) {
	// Arrange
	store := &fakeAccessRequestStore{}
	svc := admin.NewAccessRequestService(store, &fakeRoleBindingWriter{})

	// Act
	if _, _, err := svc.List(context.Background(), "proj-1", 0, "token-1"); err != nil {
		t.Fatalf("List: %v", err)
	}

	// Assert
	if store.gotListCall.projectID != "proj-1" || store.gotListCall.pageSize <= 0 || store.gotListCall.pageToken != "token-1" {
		t.Fatalf("unexpected call: %+v", store.gotListCall)
	}
}

func TestAccessRequestService_ApproveCreatesRoleBindingFromTheStoredRequestThenMarksApproved(t *testing.T) {
	// Arrange: the role binding must come from the *stored* request fields,
	// not the caller's input - Approve only takes the request id and the
	// deciding principal (design doc 10.5, mirroring GetCurrentUser's
	// "never trust a caller-supplied principal" rule for decided_by).
	pending := repo.ProjectAccessRequest{
		ID: "req-1", ProjectID: "proj-1",
		RequesterPrincipalType: rbac.PrincipalUser, RequesterPrincipalID: "alice",
		RequestedRoleID: "role-1", Status: repo.ProjectAccessRequestStatusPending,
	}
	store := &fakeAccessRequestStore{byID: map[string]repo.ProjectAccessRequest{"req-1": pending}}
	bindings := &fakeRoleBindingWriter{createID: "binding-1"}
	svc := admin.NewAccessRequestService(store, bindings)

	// Act
	_, err := svc.Approve(context.Background(), "req-1", "owner-1")

	// Assert
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	wantBinding := rbac.RoleBinding{ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}, RoleID: "role-1"}
	if len(bindings.created) != 1 || bindings.created[0] != wantBinding {
		t.Fatalf("unexpected role binding writes: %+v", bindings.created)
	}
	if store.gotApproveID != "req-1" || store.gotDeciderID != "owner-1" {
		t.Fatalf("Approve(repo) called with id=%q deciderID=%q, want req-1/owner-1", store.gotApproveID, store.gotDeciderID)
	}
}

func TestAccessRequestService_ApproveRejectsAnAlreadyDecidedRequestWithoutTouchingRoleBindings(t *testing.T) {
	// Arrange
	decided := repo.ProjectAccessRequest{ID: "req-1", ProjectID: "proj-1", Status: repo.ProjectAccessRequestStatusApproved}
	store := &fakeAccessRequestStore{byID: map[string]repo.ProjectAccessRequest{"req-1": decided}}
	bindings := &fakeRoleBindingWriter{}
	svc := admin.NewAccessRequestService(store, bindings)

	// Act
	_, err := svc.Approve(context.Background(), "req-1", "owner-1")

	// Assert
	if !errors.Is(err, admin.ErrAccessRequestNotPending) {
		t.Fatalf("got err %v, want ErrAccessRequestNotPending", err)
	}
	if len(bindings.created) != 0 {
		t.Fatalf("expected no role binding writes for an already-decided request, got %+v", bindings.created)
	}
}

func TestAccessRequestService_ApproveSurfacesRoleBindingCreationErrorWithoutMarkingApproved(t *testing.T) {
	// Arrange
	pending := repo.ProjectAccessRequest{ID: "req-1", ProjectID: "proj-1", Status: repo.ProjectAccessRequestStatusPending}
	store := &fakeAccessRequestStore{byID: map[string]repo.ProjectAccessRequest{"req-1": pending}}
	wantErr := errors.New("insert failed")
	bindings := &fakeRoleBindingWriter{createErr: wantErr}
	svc := admin.NewAccessRequestService(store, bindings)

	// Act
	_, err := svc.Approve(context.Background(), "req-1", "owner-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
	if store.gotApproveID != "" {
		t.Fatalf("expected repo.Approve to not be called when role binding creation fails, got id=%q", store.gotApproveID)
	}
}

func TestAccessRequestService_RejectDecidesWithoutCreatingARoleBinding(t *testing.T) {
	// Arrange
	rejected := repo.ProjectAccessRequest{ID: "req-1", Status: repo.ProjectAccessRequestStatusRejected}
	store := &fakeAccessRequestStore{byID: map[string]repo.ProjectAccessRequest{"req-1": rejected}}
	bindings := &fakeRoleBindingWriter{}
	svc := admin.NewAccessRequestService(store, bindings)

	// Act
	got, err := svc.Reject(context.Background(), "req-1", "owner-1")

	// Assert
	if err != nil {
		t.Fatalf("Reject: %v", err)
	}
	if got != rejected {
		t.Fatalf("got %+v, want %+v", got, rejected)
	}
	if store.gotRejectID != "req-1" || store.gotDeciderID != "owner-1" {
		t.Fatalf("Reject(repo) called with id=%q deciderID=%q, want req-1/owner-1", store.gotRejectID, store.gotDeciderID)
	}
	if len(bindings.created) != 0 {
		t.Fatalf("expected Reject to never create a role binding, got %+v", bindings.created)
	}
}

func TestAccessRequestService_RejectPropagatesRepositoryError(t *testing.T) {
	// Arrange
	wantErr := errors.New("already decided")
	store := &fakeAccessRequestStore{rejectErr: wantErr}
	svc := admin.NewAccessRequestService(store, &fakeRoleBindingWriter{})

	// Act
	_, err := svc.Reject(context.Background(), "req-1", "owner-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestAccessRequestService_WithdrawDelegatesToStoreThenReturnsUpdatedRow(t *testing.T) {
	// Arrange
	withdrawn := repo.ProjectAccessRequest{ID: "req-1", Status: repo.ProjectAccessRequestStatusWithdrawn}
	store := &fakeAccessRequestStore{byID: map[string]repo.ProjectAccessRequest{"req-1": withdrawn}}
	svc := admin.NewAccessRequestService(store, &fakeRoleBindingWriter{})

	// Act
	got, err := svc.Withdraw(context.Background(), "req-1", "alice")

	// Assert
	if err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	if store.gotWithdrawID != "req-1" || store.gotWithdrawRequesterID != "alice" {
		t.Fatalf("Withdraw(repo) called with id=%q requesterID=%q, want req-1/alice", store.gotWithdrawID, store.gotWithdrawRequesterID)
	}
	if got != withdrawn {
		t.Fatalf("got %+v, want %+v", got, withdrawn)
	}
}

func TestAccessRequestService_WithdrawPropagatesRepositoryError(t *testing.T) {
	// Arrange: e.g. repo.ErrNotFound for a non-requester or already-decided
	// request (ProjectAccessRequestRepository.Withdraw's CAS).
	wantErr := repo.ErrNotFound
	store := &fakeAccessRequestStore{withdrawErr: wantErr}
	svc := admin.NewAccessRequestService(store, &fakeRoleBindingWriter{})

	// Act
	_, err := svc.Withdraw(context.Background(), "req-1", "alice")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestAccessRequestService_ListForOperatorsPassesThroughAndClampsPageSize(t *testing.T) {
	// Arrange
	store := &fakeAccessRequestStore{}
	svc := admin.NewAccessRequestService(store, &fakeRoleBindingWriter{})

	// Act
	if _, _, err := svc.ListForOperators(context.Background(), 0, "token-1"); err != nil {
		t.Fatalf("ListForOperators: %v", err)
	}

	// Assert
	if store.gotOperatorListCall.pageSize <= 0 || store.gotOperatorListCall.pageToken != "token-1" {
		t.Fatalf("unexpected call: %+v", store.gotOperatorListCall)
	}
}
