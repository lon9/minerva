package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/lon9/minerva/pkg/rbac"
)

// roleBindingsUniqueConstraint is the name Postgres auto-generated for
// migration 000009's UNIQUE(project_id, principal_type, principal_id,
// role_id) clause - used to recognize that specific violation in Create
// rather than treating every unique-constraint error on this table (e.g. a
// future one) as "binding already exists".
const roleBindingsUniqueConstraint = "role_bindings_project_id_principal_type_principal_id_role_i_key"

// RoleBinding mirrors one row of the role_bindings table (design doc 5),
// unlike rbac.RoleBinding which carries only what pkg/rbac.EffectivePermissions
// needs (no id/created_at) and is used by ListByProject instead.
type RoleBinding struct {
	ID        string
	ProjectID string
	Principal rbac.Principal
	RoleID    string
	CreatedAt time.Time
}

type RoleBindingRepository struct {
	db querier
}

func NewRoleBindingRepository(db querier) *RoleBindingRepository {
	return &RoleBindingRepository{db: db}
}

// Create inserts binding and returns its generated id. Enforcing that a
// custom role's roles.project_id matches binding.ProjectID (design doc 4,
// "カスタムロールの適用範囲") is left to the caller (Phase 5 RoleBinding
// CRUD), matching the migration's comment on role_bindings.
func (r *RoleBindingRepository) Create(ctx context.Context, binding rbac.RoleBinding) (string, error) {
	principalType, err := principalTypeToDB(binding.Principal.Type)
	if err != nil {
		return "", err
	}

	var id string
	err = r.db.QueryRow(ctx,
		`INSERT INTO role_bindings (project_id, principal_type, principal_id, role_id) VALUES ($1, $2, $3, $4) RETURNING id`,
		binding.ProjectID, principalType, binding.Principal.ID, binding.RoleID,
	).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgerrcode.UniqueViolation && pgErr.ConstraintName == roleBindingsUniqueConstraint {
			return "", fmt.Errorf("repo: create role binding: %w", ErrRoleBindingAlreadyExists)
		}
		return "", fmt.Errorf("repo: create role binding: %w", err)
	}
	return id, nil
}

// ListByProject returns every role_bindings row scoped to projectID, ready
// to feed into rbac.EffectivePermissions.
func (r *RoleBindingRepository) ListByProject(ctx context.Context, projectID string) ([]rbac.RoleBinding, error) {
	rows, err := r.db.Query(ctx,
		`SELECT project_id, principal_type, principal_id, role_id FROM role_bindings WHERE project_id = $1`,
		projectID,
	)
	if err != nil {
		return nil, fmt.Errorf("repo: list role bindings: %w", err)
	}
	defer rows.Close()

	var result []rbac.RoleBinding
	for rows.Next() {
		var b rbac.RoleBinding
		var principalType string
		if err := rows.Scan(&b.ProjectID, &principalType, &b.Principal.ID, &b.RoleID); err != nil {
			return nil, fmt.Errorf("repo: scan role binding: %w", err)
		}
		b.Principal.Type, err = principalTypeFromDB(principalType)
		if err != nil {
			return nil, err
		}
		result = append(result, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: list role bindings: %w", err)
	}
	return result, nil
}

// ListByPrincipal returns the bindings in projectID that give principal a role.
func (r *RoleBindingRepository) ListByPrincipal(ctx context.Context, projectID string, principal rbac.Principal) ([]rbac.RoleBinding, error) {
	principalType, err := principalTypeToDB(principal.Type)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.Query(ctx,
		`SELECT project_id, principal_type, principal_id, role_id FROM role_bindings
		 WHERE project_id = $1 AND principal_type = $2 AND principal_id = $3`,
		projectID, principalType, principal.ID,
	)
	if err != nil {
		return nil, fmt.Errorf("repo: list role bindings of a principal: %w", err)
	}
	defer rows.Close()

	var result []rbac.RoleBinding
	for rows.Next() {
		var b rbac.RoleBinding
		var storedType string
		if err := rows.Scan(&b.ProjectID, &storedType, &b.Principal.ID, &b.RoleID); err != nil {
			return nil, fmt.Errorf("repo: scan role binding: %w", err)
		}
		if b.Principal.Type, err = principalTypeFromDB(storedType); err != nil {
			return nil, err
		}
		result = append(result, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: list role bindings of a principal: %w", err)
	}
	return result, nil
}

// List returns up to pageSize RoleBindings scoped to projectID, ordered by
// id, starting after pageToken (the previous page's last id, or "" for the
// first page). The returned nextPageToken is "" once the last page has
// been reached. See ServiceAccountRepository.List for why ordering is by
// id rather than created_at.
func (r *RoleBindingRepository) List(ctx context.Context, projectID string, pageSize int, pageToken string) (bindings []RoleBinding, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, project_id, principal_type, principal_id, role_id, created_at FROM role_bindings
		 WHERE project_id = $1 AND ($3 = '' OR id > $3::uuid) ORDER BY id LIMIT $2`,
		projectID, pageSize, pageToken,
	)
	if err != nil {
		return nil, "", fmt.Errorf("repo: list role bindings: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var b RoleBinding
		var principalType string
		if err := rows.Scan(&b.ID, &b.ProjectID, &principalType, &b.Principal.ID, &b.RoleID, &b.CreatedAt); err != nil {
			return nil, "", fmt.Errorf("repo: scan role binding: %w", err)
		}
		b.Principal.Type, err = principalTypeFromDB(principalType)
		if err != nil {
			return nil, "", err
		}
		bindings = append(bindings, b)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("repo: list role bindings: %w", err)
	}

	if len(bindings) == pageSize && pageSize > 0 {
		nextPageToken = bindings[len(bindings)-1].ID
	}
	return bindings, nextPageToken, nil
}

// GetByID returns the role_bindings row identified by id, including its
// project_id - IAM Admin's DeleteRoleBinding handler needs this to resolve
// which project to authorize the delete against before Delete actually
// removes the row (unlike Delete's own returned project_id, which is only
// available after the row is already gone).
func (r *RoleBindingRepository) GetByID(ctx context.Context, id string) (RoleBinding, error) {
	var b RoleBinding
	var principalType string
	err := r.db.QueryRow(ctx,
		`SELECT id, project_id, principal_type, principal_id, role_id, created_at FROM role_bindings WHERE id = $1`,
		id,
	).Scan(&b.ID, &b.ProjectID, &principalType, &b.Principal.ID, &b.RoleID, &b.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RoleBinding{}, ErrNotFound
	}
	if err != nil {
		return RoleBinding{}, fmt.Errorf("repo: get role binding: %w", err)
	}
	b.Principal.Type, err = principalTypeFromDB(principalType)
	if err != nil {
		return RoleBinding{}, err
	}
	return b, nil
}

// Delete removes the role_bindings row identified by id and returns its
// project_id, so callers (IAM Admin's cache-invalidation hook, design doc
// 6.5) know which project's L2 cache entries to bulk-delete without a
// separate lookup.
func (r *RoleBindingRepository) Delete(ctx context.Context, id string) (projectID string, err error) {
	err = r.db.QueryRow(ctx, `DELETE FROM role_bindings WHERE id = $1 RETURNING project_id`, id).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("repo: delete role binding: %w", err)
	}
	return projectID, nil
}

// DeleteUserAccessInProjects removes every RoleBinding of userID in projectIDs
// and the user's membership of every group owned by those Projects, in one
// statement, and returns the Projects that changed (so their L2 cache entries
// can be invalidated). It is what excluding a member from an Organization does
// to the Projects the Organization owns (ADR-0139); running it again finds
// nothing to remove. Only the user's own rows go: groups and bindings of other
// principals are untouched.
func (r *RoleBindingRepository) DeleteUserAccessInProjects(ctx context.Context, userID string, projectIDs []string) ([]string, error) {
	if len(projectIDs) == 0 {
		return nil, nil
	}
	rows, err := r.db.Query(ctx, `
		WITH removed_bindings AS (
			DELETE FROM role_bindings
			WHERE principal_type = 'user' AND principal_id = $1::uuid AND project_id = ANY($2::uuid[])
			RETURNING project_id
		), removed_members AS (
			DELETE FROM group_members gm USING groups g
			WHERE gm.group_id = g.id AND gm.member_type = 'user' AND gm.member_id = $1::uuid
			  AND g.project_id = ANY($2::uuid[])
			RETURNING g.project_id
		)
		SELECT DISTINCT project_id::text FROM (
			SELECT project_id FROM removed_bindings UNION ALL SELECT project_id FROM removed_members
		) changed`, userID, projectIDs)
	if err != nil {
		return nil, fmt.Errorf("repo: delete user access in projects: %w", err)
	}
	defer rows.Close()
	var affected []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("repo: scan affected project: %w", err)
		}
		affected = append(affected, id)
	}
	return affected, rows.Err()
}
