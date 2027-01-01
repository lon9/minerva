package repo

import "errors"

// ErrNotFound is returned by Get-style repository methods when no row
// matches the given id.
var ErrNotFound = errors.New("repo: not found")

// ErrRoleBindingAlreadyExists is returned by RoleBindingRepository.Create
// when a role_bindings row for the same (project_id, principal_type,
// principal_id, role_id) already exists (the UNIQUE constraint from
// migration 000009), so callers get a typed error instead of a raw
// pgconn.PgError/SQLSTATE.
var ErrRoleBindingAlreadyExists = errors.New("repo: role binding already exists")

// ErrRoleInUse is returned by RoleRepository.Delete while a role_bindings row
// still references the role (the foreign key from migration 000009), so callers
// can tell the caller to remove the bindings first instead of surfacing a raw
// SQLSTATE.
var ErrRoleInUse = errors.New("repo: role is still bound")

// ErrRoleAlreadyExists is returned when a role's name is already taken: among
// the global roles, or among one Project's custom roles.
var ErrRoleAlreadyExists = errors.New("repo: role already exists")

// ErrServiceAccountAlreadyExists is returned when a ServiceAccount's name is
// already taken within its Project.
var ErrServiceAccountAlreadyExists = errors.New("repo: service account already exists")
