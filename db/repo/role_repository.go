package repo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/rbac"
)

// Role mirrors one row of the roles table (design doc 5).
type Role struct {
	ID          string
	Type        string // "basic", "predefined", or "custom"
	ProjectID   *string
	Name        string
	Permissions rbac.PermissionSet
	// Labels holds the reserved paas.dev/managed-by label of a custom role
	// (ADR-0180). GetByIDs, the authorization read, leaves it empty.
	Labels map[string]string
}

type RoleRepository struct {
	db querier
}

func NewRoleRepository(db querier) *RoleRepository {
	return &RoleRepository{db: db}
}

// Create inserts role and returns its generated id. The roles table's CHECK
// constraint (type='custom' iff project_id is set) and partial unique
// indexes (design doc 5) are the source of truth for validity; Create
// surfaces their violation as a plain error rather than duplicating the
// rule in Go.
func (r *RoleRepository) Create(ctx context.Context, role Role) (string, error) {
	// Bytes() returns nil for an empty PermissionSet, which pgx would send
	// as SQL NULL rather than an empty bytea; permission_bitmask is NOT NULL.
	bitmask := role.Permissions.Bytes()
	if bitmask == nil {
		bitmask = []byte{}
	}

	var id string
	err := r.db.QueryRow(ctx,
		`INSERT INTO roles (type, project_id, name, permission_bitmask, labels) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		role.Type, role.ProjectID, role.Name, bitmask, managedlabel.OrEmpty(role.Labels),
	).Scan(&id)
	if err != nil {
		return "", roleWriteError("create", err)
	}
	return id, nil
}

// roleNameConstraints are the unique indexes of 000008_create_roles.up.sql: a
// global role's name, and a custom role's name within its Project.
var roleNameConstraints = map[string]bool{
	"idx_roles_global_name":         true,
	"idx_roles_custom_project_name": true,
}

// roleWriteError reports a taken role name as ErrRoleAlreadyExists.
func roleWriteError(op string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgerrcode.UniqueViolation && roleNameConstraints[pgErr.ConstraintName] {
		return fmt.Errorf("repo: %s role: %w", op, ErrRoleAlreadyExists)
	}
	return fmt.Errorf("repo: %s role: %w", op, err)
}

func (r *RoleRepository) GetByID(ctx context.Context, id string) (Role, error) {
	var role Role
	var bitmask []byte
	err := r.db.QueryRow(ctx,
		`SELECT id, type, project_id, name, permission_bitmask, labels FROM roles WHERE id = $1`,
		id,
	).Scan(&role.ID, &role.Type, &role.ProjectID, &role.Name, &bitmask, &role.Labels)
	if errors.Is(err, pgx.ErrNoRows) {
		return Role{}, ErrNotFound
	}
	if err != nil {
		return Role{}, fmt.Errorf("repo: get role: %w", err)
	}
	role.Permissions = rbac.PermissionSetFromBytes(bitmask)
	return role, nil
}

// GetByIDs returns every Role in ids in a single round trip - the batched
// counterpart to GetByID, used by services/iam/authz.Service to resolve all
// role_ids referenced by a project's RoleBindings without an N+1 query per
// distinct RoleID. A requested id with no matching row is simply absent
// from the result (no error); callers that need "all ids exist" must check
// completeness themselves.
func (r *RoleRepository) GetByIDs(ctx context.Context, ids []string) ([]Role, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.db.Query(ctx,
		`SELECT id, type, project_id, name, permission_bitmask FROM roles WHERE id = ANY($1::uuid[])`,
		ids,
	)
	if err != nil {
		return nil, fmt.Errorf("repo: get roles: %w", err)
	}
	defer rows.Close()

	var roles []Role
	for rows.Next() {
		var role Role
		var bitmask []byte
		if err := rows.Scan(&role.ID, &role.Type, &role.ProjectID, &role.Name, &bitmask); err != nil {
			return nil, fmt.Errorf("repo: scan role: %w", err)
		}
		role.Permissions = rbac.PermissionSetFromBytes(bitmask)
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: get roles: %w", err)
	}
	return roles, nil
}

// GetByName looks up a basic or predefined role by its globally-unique name
// (idx_roles_global_name). Custom roles are excluded since their names are
// only unique within their owning Project, not globally.
func (r *RoleRepository) GetByName(ctx context.Context, name string) (Role, error) {
	var role Role
	var bitmask []byte
	err := r.db.QueryRow(ctx,
		`SELECT id, type, project_id, name, permission_bitmask FROM roles WHERE name = $1 AND type IN ('basic', 'predefined')`,
		name,
	).Scan(&role.ID, &role.Type, &role.ProjectID, &role.Name, &bitmask)
	if errors.Is(err, pgx.ErrNoRows) {
		return Role{}, ErrNotFound
	}
	if err != nil {
		return Role{}, fmt.Errorf("repo: get role by name: %w", err)
	}
	role.Permissions = rbac.PermissionSetFromBytes(bitmask)
	return role, nil
}

// UpdatePermissions overwrites id's permission_bitmask (used by
// RegisterPredefinedRole/basic-role seeding to idempotently re-register a
// role with an updated permission_keys list).
func (r *RoleRepository) UpdatePermissions(ctx context.Context, id string, permissions rbac.PermissionSet) error {
	bitmask := permissions.Bytes()
	if bitmask == nil {
		bitmask = []byte{}
	}

	tag, err := r.db.Exec(ctx, `UPDATE roles SET permission_bitmask = $1 WHERE id = $2`, bitmask, id)
	if err != nil {
		return fmt.Errorf("repo: update role permissions: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Update overwrites id's name and permission_bitmask in one statement
// (iam_admin.proto's UpdateCustomRoleRequest always supplies both
// together). Enforcing that id refers to a custom role, not a
// basic/predefined one, is left to the caller (Phase 5 CustomRole CRUD),
// matching Create's project_id-vs-type validation split. The write happens only
// while the role still has expectedName and expected (etag.ErrMismatch
// otherwise), so the caller's etag check and this write are one atomic step.
func (r *RoleRepository) Update(ctx context.Context, id, name string, permissions rbac.PermissionSet, expectedName string, expected rbac.PermissionSet) error {
	bitmask := permissions.Bytes()
	if bitmask == nil {
		bitmask = []byte{}
	}

	expectedBitmask := expected.Bytes()
	if expectedBitmask == nil {
		expectedBitmask = []byte{}
	}

	tag, err := r.db.Exec(ctx,
		`UPDATE roles SET name = $1, permission_bitmask = $2 WHERE id = $3 AND name = $4 AND permission_bitmask = $5`,
		name, bitmask, id, expectedName, expectedBitmask)
	if err != nil {
		return roleWriteError("update", err)
	}
	if tag.RowsAffected() == 0 {
		if _, err := r.GetByID(ctx, id); err != nil {
			return err
		}
		return etag.ErrMismatch
	}
	return nil
}

// List returns up to pageSize Roles ordered by id, starting after
// pageToken (the previous page's last id, or "" for the first page). When
// projectID is "" only global (basic/predefined) roles are returned; when
// set, the global roles plus projectID's own custom roles are returned
// together (iam_admin.proto ListRolesRequest doc comment). The returned
// nextPageToken is "" once the last page has been reached.
func (r *RoleRepository) List(ctx context.Context, projectID string, pageSize int, pageToken string) (roles []Role, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, type, project_id, name, permission_bitmask, labels FROM roles
		WHERE (
			($1 = '' AND project_id IS NULL)
			OR ($1 <> '' AND (project_id IS NULL OR project_id = $1::uuid))
		)
		AND ($3 = '' OR id > $3::uuid)
		ORDER BY id LIMIT $2`,
		projectID, pageSize, pageToken,
	)
	if err != nil {
		return nil, "", fmt.Errorf("repo: list roles: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var role Role
		var bitmask []byte
		if err := rows.Scan(&role.ID, &role.Type, &role.ProjectID, &role.Name, &bitmask, &role.Labels); err != nil {
			return nil, "", fmt.Errorf("repo: scan role: %w", err)
		}
		role.Permissions = rbac.PermissionSetFromBytes(bitmask)
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("repo: list roles: %w", err)
	}

	if len(roles) == pageSize && pageSize > 0 {
		nextPageToken = roles[len(roles)-1].ID
	}
	return roles, nextPageToken, nil
}

func (r *RoleRepository) Delete(ctx context.Context, id string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM roles WHERE id = $1`, id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgerrcode.ForeignKeyViolation {
			return fmt.Errorf("repo: delete role: %w", ErrRoleInUse)
		}
		return fmt.Errorf("repo: delete role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
