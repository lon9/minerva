package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/pkg/rbac"
)

// ProjectAccessRequest statuses (design doc 10.5). Rejecting or approving an
// already-decided request is refused (see Approve/Reject) so a request can
// only leave "pending" once.
const (
	ProjectAccessRequestStatusPending   = "pending"
	ProjectAccessRequestStatusApproved  = "approved"
	ProjectAccessRequestStatusRejected  = "rejected"
	ProjectAccessRequestStatusWithdrawn = "withdrawn"
)

// ProjectAccessRequest mirrors one row of the project_access_requests table
// (design doc 10.5). Approving a request does not create the resulting
// role_bindings row itself - that is the caller's job (Phase 5
// RoleBindingRepository.Create), matching Approve's narrow responsibility of
// only transitioning this row's status.
type ProjectAccessRequest struct {
	ID                     string
	ProjectID              string
	RequesterPrincipalType rbac.PrincipalType
	RequesterPrincipalID   string
	RequestedRoleID        string
	Status                 string
	Reason                 string
	DecidedBy              *string
	DecidedAt              *time.Time
	CreatedAt              time.Time
}

type ProjectAccessRequestRepository struct {
	db querier
}

func NewProjectAccessRequestRepository(db querier) *ProjectAccessRequestRepository {
	return &ProjectAccessRequestRepository{db: db}
}

// Create inserts req as a new "pending" request and returns its generated id.
func (r *ProjectAccessRequestRepository) Create(ctx context.Context, req ProjectAccessRequest) (string, error) {
	principalType, err := principalTypeToDB(req.RequesterPrincipalType)
	if err != nil {
		return "", err
	}

	var id string
	err = r.db.QueryRow(ctx,
		`INSERT INTO project_access_requests (project_id, requester_principal_type, requester_principal_id, requested_role_id, reason)
		 VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		req.ProjectID, principalType, req.RequesterPrincipalID, req.RequestedRoleID, req.Reason,
	).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("repo: create project access request: %w", err)
	}
	return id, nil
}

func (r *ProjectAccessRequestRepository) GetByID(ctx context.Context, id string) (ProjectAccessRequest, error) {
	var req ProjectAccessRequest
	var principalType string
	var reason *string
	err := r.db.QueryRow(ctx,
		`SELECT id, project_id, requester_principal_type, requester_principal_id, requested_role_id, status, reason, decided_by, decided_at, created_at
		 FROM project_access_requests WHERE id = $1`,
		id,
	).Scan(&req.ID, &req.ProjectID, &principalType, &req.RequesterPrincipalID, &req.RequestedRoleID, &req.Status, &reason, &req.DecidedBy, &req.DecidedAt, &req.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProjectAccessRequest{}, ErrNotFound
	}
	if err != nil {
		return ProjectAccessRequest{}, fmt.Errorf("repo: get project access request: %w", err)
	}
	req.RequesterPrincipalType, err = principalTypeFromDB(principalType)
	if err != nil {
		return ProjectAccessRequest{}, err
	}
	if reason != nil {
		req.Reason = *reason
	}
	return req, nil
}

// Approve transitions id from "pending" to "approved" and records deciderID.
// It does not create the resulting role_bindings row itself - see the
// ProjectAccessRequest doc comment. Returns ErrNotFound if id doesn't exist
// or is no longer pending (already approved/rejected), so a decision can't
// be made twice.
func (r *ProjectAccessRequestRepository) Approve(ctx context.Context, id, deciderID string) error {
	return r.decide(ctx, id, deciderID, ProjectAccessRequestStatusApproved)
}

// Reject transitions id from "pending" to "rejected" and records deciderID,
// without creating any role_bindings row (design doc 10.5). See Approve for
// the already-decided error case.
func (r *ProjectAccessRequestRepository) Reject(ctx context.Context, id, deciderID string) error {
	return r.decide(ctx, id, deciderID, ProjectAccessRequestStatusRejected)
}

// Withdraw transitions id from "pending" to "withdrawn", but only when
// requesterID matches the request's own requester (ADR-0023 task 4: only the
// requester themselves may retract their own request). Unlike decide, it
// never records a decider - a withdrawal is the requester's own action, not
// someone else's decision, so decided_by/decided_at stay NULL. Returns
// ErrNotFound if id doesn't exist, is no longer pending, or requesterID
// doesn't match, matching decide's "can't happen twice" behavior for
// Approve/Reject.
func (r *ProjectAccessRequestRepository) Withdraw(ctx context.Context, id, requesterID string) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE project_access_requests SET status = $1
		 WHERE id = $2 AND status = $3 AND requester_principal_id = $4`,
		ProjectAccessRequestStatusWithdrawn, id, ProjectAccessRequestStatusPending, requesterID,
	)
	if err != nil {
		return fmt.Errorf("repo: withdraw project access request: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *ProjectAccessRequestRepository) decide(ctx context.Context, id, deciderID, status string) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE project_access_requests SET status = $1, decided_by = $2, decided_at = now()
		 WHERE id = $3 AND status = $4`,
		status, deciderID, id, ProjectAccessRequestStatusPending,
	)
	if err != nil {
		return fmt.Errorf("repo: decide project access request: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListByProject returns up to pageSize requests scoped to projectID
// (regardless of status - reviewing pending, and auditing past, decisions
// share this same listing per design doc 10.5), ordered by id, starting
// after pageToken (the previous page's last id, or "" for the first page).
// See ServiceAccountRepository.List for why ordering is by id rather than
// created_at.
func (r *ProjectAccessRequestRepository) ListByProject(ctx context.Context, projectID string, pageSize int, pageToken string) (requests []ProjectAccessRequest, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, project_id, requester_principal_type, requester_principal_id, requested_role_id, status, reason, decided_by, decided_at, created_at
		 FROM project_access_requests
		 WHERE project_id = $1 AND ($3 = '' OR id > $3::uuid) ORDER BY id LIMIT $2`,
		projectID, pageSize, pageToken,
	)
	if err != nil {
		return nil, "", fmt.Errorf("repo: list project access requests: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var req ProjectAccessRequest
		var principalType string
		var reason *string
		if err := rows.Scan(&req.ID, &req.ProjectID, &principalType, &req.RequesterPrincipalID, &req.RequestedRoleID, &req.Status, &reason, &req.DecidedBy, &req.DecidedAt, &req.CreatedAt); err != nil {
			return nil, "", fmt.Errorf("repo: scan project access request: %w", err)
		}
		req.RequesterPrincipalType, err = principalTypeFromDB(principalType)
		if err != nil {
			return nil, "", err
		}
		if reason != nil {
			req.Reason = *reason
		}
		requests = append(requests, req)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("repo: list project access requests: %w", err)
	}

	if len(requests) == pageSize && pageSize > 0 {
		nextPageToken = requests[len(requests)-1].ID
	}
	return requests, nextPageToken, nil
}

// ListByOperatorRequester returns up to pageSize requests, regardless of
// project or status, whose requester is a registered Platform Operator
// (ADR-0023 Decision 2: "`platform_operators`とJOINしrequesterがOperator
// 登録済みの行のみを全件横断的に返す — Operator全員で共有するキュー"). A
// requester who is later revoked as Operator (PlatformOperatorRepository.
// Revoke) stops appearing here even for requests they made while still an
// Operator - membership is evaluated at read time, not frozen at request
// creation. See ListByProject for the pagination convention.
func (r *ProjectAccessRequestRepository) ListByOperatorRequester(ctx context.Context, pageSize int, pageToken string) (requests []ProjectAccessRequest, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx,
		`SELECT r.id, r.project_id, r.requester_principal_type, r.requester_principal_id, r.requested_role_id, r.status, r.reason, r.decided_by, r.decided_at, r.created_at
		 FROM project_access_requests r
		 JOIN platform_operators o ON o.user_id = r.requester_principal_id
		 WHERE ($2 = '' OR r.id > $2::uuid) ORDER BY r.id LIMIT $1`,
		pageSize, pageToken,
	)
	if err != nil {
		return nil, "", fmt.Errorf("repo: list project access requests by operator requester: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var req ProjectAccessRequest
		var principalType string
		var reason *string
		if err := rows.Scan(&req.ID, &req.ProjectID, &principalType, &req.RequesterPrincipalID, &req.RequestedRoleID, &req.Status, &reason, &req.DecidedBy, &req.DecidedAt, &req.CreatedAt); err != nil {
			return nil, "", fmt.Errorf("repo: scan project access request: %w", err)
		}
		req.RequesterPrincipalType, err = principalTypeFromDB(principalType)
		if err != nil {
			return nil, "", err
		}
		if reason != nil {
			req.Reason = *reason
		}
		requests = append(requests, req)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("repo: list project access requests by operator requester: %w", err)
	}

	if len(requests) == pageSize && pageSize > 0 {
		nextPageToken = requests[len(requests)-1].ID
	}
	return requests, nextPageToken, nil
}
