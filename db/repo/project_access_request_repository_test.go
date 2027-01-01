package repo_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

func createAccessRequestFixtureRole(ctx context.Context, t *testing.T, roles *repo.RoleRepository) string {
	t.Helper()
	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: t.Name() + "-role", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create fixture role: %v", err)
	}
	return roleID
}

func TestProjectAccessRequestRepository_CreateThenGetByIDReturnsPendingRequest(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	requests := repo.NewProjectAccessRequestRepository(pool)

	roleID := createAccessRequestFixtureRole(ctx, t, roles)

	var requesterID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "requester1@example.com").Scan(&requesterID); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}

	const projectID = "00000000-0000-0000-0000-000000000020"
	req := repo.ProjectAccessRequest{
		ProjectID:              projectID,
		RequesterPrincipalType: rbac.PrincipalUser,
		RequesterPrincipalID:   requesterID,
		RequestedRoleID:        roleID,
		Reason:                 "support ticket #123",
	}

	id, err := requests.Create(ctx, req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := requests.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.Status != repo.ProjectAccessRequestStatusPending {
		t.Fatalf("expected new request to be pending, got %q", got.Status)
	}
	if got.ProjectID != projectID || got.RequestedRoleID != roleID || got.RequesterPrincipalID != requesterID {
		t.Fatalf("unexpected request: %+v", got)
	}
	if got.Reason != "support ticket #123" {
		t.Fatalf("unexpected reason: %q", got.Reason)
	}
	if got.DecidedBy != nil {
		t.Fatalf("expected DecidedBy to be nil for a pending request, got %v", got.DecidedBy)
	}
}

func TestProjectAccessRequestRepository_GetByIDReturnsErrNotFoundForUnknownID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	requests := repo.NewProjectAccessRequestRepository(pool)

	_, err := requests.GetByID(ctx, "00000000-0000-0000-0000-000000000099")
	if err != repo.ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestProjectAccessRequestRepository_ApproveSetsStatusAndDecider(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	requests := repo.NewProjectAccessRequestRepository(pool)

	roleID := createAccessRequestFixtureRole(ctx, t, roles)

	var requesterID, deciderID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "requester2@example.com").Scan(&requesterID); err != nil {
		t.Fatalf("insert requester: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "decider1@example.com").Scan(&deciderID); err != nil {
		t.Fatalf("insert decider: %v", err)
	}

	id, err := requests.Create(ctx, repo.ProjectAccessRequest{
		ProjectID:              "00000000-0000-0000-0000-000000000021",
		RequesterPrincipalType: rbac.PrincipalUser,
		RequesterPrincipalID:   requesterID,
		RequestedRoleID:        roleID,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := requests.Approve(ctx, id, deciderID); err != nil {
		t.Fatalf("Approve: %v", err)
	}

	got, err := requests.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID after approve: %v", err)
	}
	if got.Status != repo.ProjectAccessRequestStatusApproved {
		t.Fatalf("expected approved status, got %q", got.Status)
	}
	if got.DecidedBy == nil || *got.DecidedBy != deciderID {
		t.Fatalf("expected DecidedBy %q, got %v", deciderID, got.DecidedBy)
	}
	if got.DecidedAt == nil {
		t.Fatal("expected DecidedAt to be set after approve")
	}
}

func TestProjectAccessRequestRepository_RejectSetsStatusAndDecider(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	requests := repo.NewProjectAccessRequestRepository(pool)

	roleID := createAccessRequestFixtureRole(ctx, t, roles)

	var requesterID, deciderID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "requester3@example.com").Scan(&requesterID); err != nil {
		t.Fatalf("insert requester: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "decider2@example.com").Scan(&deciderID); err != nil {
		t.Fatalf("insert decider: %v", err)
	}

	id, err := requests.Create(ctx, repo.ProjectAccessRequest{
		ProjectID:              "00000000-0000-0000-0000-000000000022",
		RequesterPrincipalType: rbac.PrincipalUser,
		RequesterPrincipalID:   requesterID,
		RequestedRoleID:        roleID,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := requests.Reject(ctx, id, deciderID); err != nil {
		t.Fatalf("Reject: %v", err)
	}

	got, err := requests.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID after reject: %v", err)
	}
	if got.Status != repo.ProjectAccessRequestStatusRejected {
		t.Fatalf("expected rejected status, got %q", got.Status)
	}
	if got.DecidedBy == nil || *got.DecidedBy != deciderID {
		t.Fatalf("expected DecidedBy %q, got %v", deciderID, got.DecidedBy)
	}
}

func TestProjectAccessRequestRepository_ApproveOnAlreadyDecidedRequestReturnsErrNotFound(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	requests := repo.NewProjectAccessRequestRepository(pool)

	roleID := createAccessRequestFixtureRole(ctx, t, roles)

	var requesterID, deciderID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "requester4@example.com").Scan(&requesterID); err != nil {
		t.Fatalf("insert requester: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "decider3@example.com").Scan(&deciderID); err != nil {
		t.Fatalf("insert decider: %v", err)
	}

	id, err := requests.Create(ctx, repo.ProjectAccessRequest{
		ProjectID:              "00000000-0000-0000-0000-000000000023",
		RequesterPrincipalType: rbac.PrincipalUser,
		RequesterPrincipalID:   requesterID,
		RequestedRoleID:        roleID,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := requests.Approve(ctx, id, deciderID); err != nil {
		t.Fatalf("first Approve: %v", err)
	}

	if err := requests.Reject(ctx, id, deciderID); err != repo.ErrNotFound {
		t.Fatalf("expected ErrNotFound rejecting an already-decided request, got %v", err)
	}
}

func TestProjectAccessRequestRepository_WithdrawSetsStatusToWithdrawn(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	requests := repo.NewProjectAccessRequestRepository(pool)

	roleID := createAccessRequestFixtureRole(ctx, t, roles)

	var requesterID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "withdrawer1@example.com").Scan(&requesterID); err != nil {
		t.Fatalf("insert requester: %v", err)
	}

	id, err := requests.Create(ctx, repo.ProjectAccessRequest{
		ProjectID:              "00000000-0000-0000-0000-000000000026",
		RequesterPrincipalType: rbac.PrincipalUser,
		RequesterPrincipalID:   requesterID,
		RequestedRoleID:        roleID,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := requests.Withdraw(ctx, id, requesterID); err != nil {
		t.Fatalf("Withdraw: %v", err)
	}

	got, err := requests.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID after withdraw: %v", err)
	}
	if got.Status != repo.ProjectAccessRequestStatusWithdrawn {
		t.Fatalf("expected withdrawn status, got %q", got.Status)
	}
	if got.DecidedBy != nil {
		t.Fatalf("expected DecidedBy to stay nil for a withdrawal (not a decider action), got %v", got.DecidedBy)
	}
}

func TestProjectAccessRequestRepository_WithdrawByNonRequesterReturnsErrNotFound(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	requests := repo.NewProjectAccessRequestRepository(pool)

	roleID := createAccessRequestFixtureRole(ctx, t, roles)

	var requesterID, otherID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "withdrawer2@example.com").Scan(&requesterID); err != nil {
		t.Fatalf("insert requester: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "notrequester@example.com").Scan(&otherID); err != nil {
		t.Fatalf("insert other user: %v", err)
	}

	id, err := requests.Create(ctx, repo.ProjectAccessRequest{
		ProjectID:              "00000000-0000-0000-0000-000000000027",
		RequesterPrincipalType: rbac.PrincipalUser,
		RequesterPrincipalID:   requesterID,
		RequestedRoleID:        roleID,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := requests.Withdraw(ctx, id, otherID); err != repo.ErrNotFound {
		t.Fatalf("expected ErrNotFound withdrawing as a non-requester, got %v", err)
	}

	got, err := requests.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.Status != repo.ProjectAccessRequestStatusPending {
		t.Fatalf("expected status to remain pending after a rejected withdraw attempt, got %q", got.Status)
	}
}

func TestProjectAccessRequestRepository_WithdrawOnAlreadyDecidedRequestReturnsErrNotFound(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	requests := repo.NewProjectAccessRequestRepository(pool)

	roleID := createAccessRequestFixtureRole(ctx, t, roles)

	var requesterID, deciderID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "withdrawer3@example.com").Scan(&requesterID); err != nil {
		t.Fatalf("insert requester: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "decider4@example.com").Scan(&deciderID); err != nil {
		t.Fatalf("insert decider: %v", err)
	}

	id, err := requests.Create(ctx, repo.ProjectAccessRequest{
		ProjectID:              "00000000-0000-0000-0000-000000000028",
		RequesterPrincipalType: rbac.PrincipalUser,
		RequesterPrincipalID:   requesterID,
		RequestedRoleID:        roleID,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := requests.Approve(ctx, id, deciderID); err != nil {
		t.Fatalf("Approve: %v", err)
	}

	if err := requests.Withdraw(ctx, id, requesterID); err != repo.ErrNotFound {
		t.Fatalf("expected ErrNotFound withdrawing an already-decided request, got %v", err)
	}
}

func TestProjectAccessRequestRepository_ListByOperatorRequesterReturnsOnlyOperatorRequests(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	requests := repo.NewProjectAccessRequestRepository(pool)
	ops := repo.NewPlatformOperatorRepository(pool)

	roleID := createAccessRequestFixtureRole(ctx, t, roles)

	var operatorID, nonOperatorID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "list-operator@example.com").Scan(&operatorID); err != nil {
		t.Fatalf("insert operator user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "list-nonoperator@example.com").Scan(&nonOperatorID); err != nil {
		t.Fatalf("insert non-operator user: %v", err)
	}
	if err := ops.Register(ctx, operatorID); err != nil {
		t.Fatalf("register operator: %v", err)
	}

	wantID, err := requests.Create(ctx, repo.ProjectAccessRequest{
		ProjectID:              "00000000-0000-0000-0000-000000000031",
		RequesterPrincipalType: rbac.PrincipalUser,
		RequesterPrincipalID:   operatorID,
		RequestedRoleID:        roleID,
	})
	if err != nil {
		t.Fatalf("create operator request: %v", err)
	}
	if _, err := requests.Create(ctx, repo.ProjectAccessRequest{
		ProjectID:              "00000000-0000-0000-0000-000000000032",
		RequesterPrincipalType: rbac.PrincipalUser,
		RequesterPrincipalID:   nonOperatorID,
		RequestedRoleID:        roleID,
	}); err != nil {
		t.Fatalf("create non-operator request: %v", err)
	}

	page, nextPageToken, err := requests.ListByOperatorRequester(ctx, 10, "")
	if err != nil {
		t.Fatalf("ListByOperatorRequester: %v", err)
	}
	if len(page) != 1 || page[0].ID != wantID {
		t.Fatalf("expected exactly the operator's request, got %+v", page)
	}
	if nextPageToken != "" {
		t.Fatalf("expected empty next_page_token when the page isn't full, got %q", nextPageToken)
	}
}

func TestProjectAccessRequestRepository_ListByProjectReturnsOnlyMatchingProjectRequests(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	requests := repo.NewProjectAccessRequestRepository(pool)

	roleID := createAccessRequestFixtureRole(ctx, t, roles)

	var requesterID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "requester5@example.com").Scan(&requesterID); err != nil {
		t.Fatalf("insert requester: %v", err)
	}

	const projectID = "00000000-0000-0000-0000-000000000024"
	const otherProjectID = "00000000-0000-0000-0000-000000000025"

	wantID, err := requests.Create(ctx, repo.ProjectAccessRequest{
		ProjectID:              projectID,
		RequesterPrincipalType: rbac.PrincipalUser,
		RequesterPrincipalID:   requesterID,
		RequestedRoleID:        roleID,
	})
	if err != nil {
		t.Fatalf("create in-project request: %v", err)
	}
	if _, err := requests.Create(ctx, repo.ProjectAccessRequest{
		ProjectID:              otherProjectID,
		RequesterPrincipalType: rbac.PrincipalUser,
		RequesterPrincipalID:   requesterID,
		RequestedRoleID:        roleID,
	}); err != nil {
		t.Fatalf("create other-project request: %v", err)
	}

	page, nextPageToken, err := requests.ListByProject(ctx, projectID, 10, "")
	if err != nil {
		t.Fatalf("ListByProject: %v", err)
	}
	if len(page) != 1 || page[0].ID != wantID {
		t.Fatalf("expected exactly the in-project request, got %+v", page)
	}
	if nextPageToken != "" {
		t.Fatalf("expected empty next_page_token when the page isn't full, got %q", nextPageToken)
	}
}
