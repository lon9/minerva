package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/rbac"
)

// defaultRolePageSize/maxRolePageSize follow the same AIP-158
// fallback/clamp policy as UserService's page size constants.
const (
	defaultRolePageSize = 50
	maxRolePageSize     = 200
)

// ErrRoleNotCustom is returned by CustomRoleService.Update/Delete when the
// target role_id refers to a basic/predefined (global) role instead of a
// custom one - iam_admin.proto's UpdateCustomRoleRequest/
// DeleteCustomRoleRequest must not be usable to rewrite or remove those.
var ErrRoleNotCustom = errors.New("admin: role is not a custom role")

// customRoleStore is the subset of *repo.RoleRepository CustomRoleService
// needs.
type customRoleStore interface {
	Create(ctx context.Context, role repo.Role) (string, error)
	GetByID(ctx context.Context, id string) (repo.Role, error)
	Update(ctx context.Context, id, name string, permissions rbac.PermissionSet, expectedName string, expected rbac.PermissionSet) error
	Delete(ctx context.Context, id string) error
	List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.Role, string, error)
}

// CustomRoleService implements IAM Admin's CustomRole and generic Role RPCs
// (iam_admin.proto): CreateCustomRole, UpdateCustomRole, DeleteCustomRole,
// GetRole, ListRoles. GetRole/ListRoles are generic across all role kinds
// (design doc 4) - only Create/Update/Delete are restricted to custom
// roles, matching the request message names.
type CustomRoleService struct {
	roles       customRoleStore
	permissions permissionCatalogReader
	cache       effectivePermissionsInvalidator
}

func NewCustomRoleService(roles customRoleStore, permissions permissionCatalogReader, cache effectivePermissionsInvalidator) *CustomRoleService {
	return &CustomRoleService{roles: roles, permissions: permissions, cache: cache}
}

// Create inserts a custom role scoped to projectID, translating
// permissionKeys into a permission_bitmask via the current catalog (design
// doc 9).
func (s *CustomRoleService) Create(ctx context.Context, projectID, name string, permissionKeys []string, labels map[string]string) (repo.Role, error) {
	permissions, err := resolvePermissionSet(ctx, s.permissions, permissionKeys)
	if err != nil {
		return repo.Role{}, fmt.Errorf("admin: create custom role %q: %w", name, err)
	}

	id, err := s.roles.Create(ctx, repo.Role{
		Type:        "custom",
		ProjectID:   &projectID,
		Name:        name,
		Permissions: permissions,
		Labels:      labels,
	})
	if err != nil {
		return repo.Role{}, err
	}
	return s.roles.GetByID(ctx, id)
}

// Get returns the role identified by id, of any kind (basic, predefined, or
// custom).
func (s *CustomRoleService) Get(ctx context.Context, id string) (repo.Role, error) {
	return s.roles.GetByID(ctx, id)
}

// List clamps pageSize into [1, maxRolePageSize] before delegating to the
// repository's List, which returns only global roles when projectID is ""
// and global-plus-project's-custom roles when it is set.
func (s *CustomRoleService) List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.Role, string, error) {
	pageSize = clampPageSize(pageSize, defaultRolePageSize, maxRolePageSize)
	return s.roles.List(ctx, projectID, pageSize, pageToken)
}

// Update overwrites id's name and permission_bitmask, rejecting id if it is
// not a custom role, then invalidates id's (single) owning project's L2
// cache: unlike a Group, a custom role belongs to exactly one project, so
// there is no ancestor chain to resolve (design doc 6.5, 4 "カスタムロール
// の適用範囲").
func (s *CustomRoleService) Update(ctx context.Context, id, name string, permissionKeys []string, tag string) (repo.Role, error) {
	role, err := s.roles.GetByID(ctx, id)
	if err != nil {
		return repo.Role{}, err
	}
	if role.Type != "custom" {
		return repo.Role{}, fmt.Errorf("%w: %s", ErrRoleNotCustom, id)
	}
	if err := etag.Check(RoleETag(role), tag); err != nil {
		return repo.Role{}, err
	}

	permissions, err := resolvePermissionSet(ctx, s.permissions, permissionKeys)
	if err != nil {
		return repo.Role{}, fmt.Errorf("admin: update custom role %s: %w", id, err)
	}

	if err := s.roles.Update(ctx, id, name, permissions, role.Name, role.Permissions); err != nil {
		return repo.Role{}, err
	}

	if err := s.cache.InvalidateProject(ctx, *role.ProjectID); err != nil {
		return repo.Role{}, fmt.Errorf("admin: custom role %s updated but invalidating cache for project %s failed: %w", id, *role.ProjectID, err)
	}

	return s.roles.GetByID(ctx, id)
}

// Delete removes id's Role row, rejecting id if it is not a custom role.
// No cache invalidation is needed here: role_bindings.role_id has an FK
// with no cascade, so the delete itself fails if any binding still
// references id (the caller must remove those bindings first via
// RoleBindingService, which already invalidates their project's cache).
func (s *CustomRoleService) Delete(ctx context.Context, id string) error {
	role, err := s.roles.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if role.Type != "custom" {
		return fmt.Errorf("%w: %s", ErrRoleNotCustom, id)
	}
	return s.roles.Delete(ctx, id)
}

// RoleETag covers what UpdateCustomRole can change.
func RoleETag(r repo.Role) string {
	return etag.FromContent(r.Name, r.Permissions.Bytes())
}
