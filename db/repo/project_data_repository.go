package repo

import (
	"context"
	"fmt"
)

// ProjectDataRepository removes everything IAM stores for a Project that is
// being deleted (ADR-0074 addendum (a): IAM implements OnProjectDeleted like
// any other service).
type ProjectDataRepository struct {
	db querier
}

func NewProjectDataRepository(db querier) *ProjectDataRepository {
	return &ProjectDataRepository{db: db}
}

// DeleteAuthorizationData deletes the project's RoleBindings (and those in
// other Projects that name this Project's agent as the principal, ADR-0132), group
// memberships (rows of the project's groups, and rows naming one of them as a
// nested member), groups, custom roles and access requests in one atomic
// statement. It does not touch ServiceAccounts (their Hydra clients must be
// removed too, so the service layer deletes them one by one) or the
// project_states row (the DELETED tombstone must keep denying the project).
//
// Idempotent: deleting a project with nothing left is not an error, so the
// deletion cascade may call it repeatedly.
func (r *ProjectDataRepository) DeleteAuthorizationData(ctx context.Context, projectID string) error {
	_, err := r.db.Exec(ctx, `
WITH project_groups AS (
    SELECT id FROM groups WHERE project_id = $1
), del_bindings AS (
    DELETE FROM role_bindings
    WHERE project_id = $1
       OR (principal_type = 'project_agent' AND principal_id = $1)
), del_members AS (
    DELETE FROM group_members
    WHERE group_id IN (SELECT id FROM project_groups)
       OR (member_type = 'group' AND member_id IN (SELECT id FROM project_groups))
), del_requests AS (
    DELETE FROM project_access_requests WHERE project_id = $1
), del_groups AS (
    DELETE FROM groups WHERE project_id = $1
)
DELETE FROM roles WHERE type = 'custom' AND project_id = $1`, projectID)
	if err != nil {
		return fmt.Errorf("repo: delete authorization data of project %s: %w", projectID, err)
	}
	return nil
}
