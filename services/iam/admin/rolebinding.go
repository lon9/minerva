package admin

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

// effectivePermissionsInvalidator is the subset of *cache.EffectivePermissionsCache
// (db/cache) IAM Admin needs to bulk-invalidate a project's L2
// effective-permissions entries after a write that changes what they should
// compute to (design doc 6.5).
type effectivePermissionsInvalidator interface {
	InvalidateProject(ctx context.Context, projectID string) error
}

// roleBindingWriter is the subset of *repo.RoleBindingRepository
// RoleBindingService needs.
type roleBindingWriter interface {
	Create(ctx context.Context, binding rbac.RoleBinding) (string, error)
	GetByID(ctx context.Context, id string) (repo.RoleBinding, error)
	Delete(ctx context.Context, id string) (projectID string, err error)
	List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.RoleBinding, string, error)
	ListByPrincipal(ctx context.Context, projectID string, principal rbac.Principal) ([]rbac.RoleBinding, error)
}

// defaultRoleBindingPageSize/maxRoleBindingPageSize follow the same AIP-158
// fallback/clamp policy as UserService's page size constants.
const (
	defaultRoleBindingPageSize = 50
	maxRoleBindingPageSize     = 200
)

// RoleBindingService wraps repo.RoleBindingRepository writes with L2 (Valkey)
// cache invalidation (design doc 6.5): a RoleBinding create or delete
// bulk-deletes iam:effective_perms:{project_id}:* for the affected project
// immediately after the write commits, since L2 entries are not TTL'd and
// would otherwise stay stale indefinitely.
//
// This is not the full RoleBinding CRUD surface (project_id/custom-role
// scoping validation is Phase 5 IamAdminService) - it exists now because
// push-based L2 invalidation is a Phase 4 task independent of Phase 5's
// broader CRUD, and Phase 5 is expected to build on top of this rather than
// duplicate it.
type RoleBindingService struct {
	bindings roleBindingWriter
	cache    effectivePermissionsInvalidator
}

func NewRoleBindingService(bindings roleBindingWriter, cache effectivePermissionsInvalidator) *RoleBindingService {
	return &RoleBindingService{bindings: bindings, cache: cache}
}

// Create inserts binding and then invalidates its project's L2 cache. The
// returned id is valid even if the invalidation itself fails - the write
// already committed - but callers must still treat a non-nil error as
// "the change may not be visible everywhere yet" and retry/alert rather
// than silently ignore it (design doc 6.5: no TTL means a stale entry never
// self-corrects).
func (s *RoleBindingService) Create(ctx context.Context, binding rbac.RoleBinding) (string, error) {
	id, err := s.bindings.Create(ctx, binding)
	if err != nil {
		return "", err
	}
	if err := s.cache.InvalidateProject(ctx, binding.ProjectID); err != nil {
		return id, fmt.Errorf("admin: role binding %s created but invalidating cache for project %s failed: %w", id, binding.ProjectID, err)
	}
	return id, nil
}

// Get returns the role_bindings row identified by id, including its
// project_id - used by the Connect handler to authorize a DeleteRoleBinding
// call against the binding's owning project before the delete happens.
func (s *RoleBindingService) Get(ctx context.Context, id string) (repo.RoleBinding, error) {
	return s.bindings.GetByID(ctx, id)
}

// Delete removes the role_bindings row identified by id and then
// invalidates its project's L2 cache.
func (s *RoleBindingService) Delete(ctx context.Context, id string) error {
	projectID, err := s.bindings.Delete(ctx, id)
	if err != nil {
		return err
	}
	if err := s.cache.InvalidateProject(ctx, projectID); err != nil {
		return fmt.Errorf("admin: role binding %s deleted but invalidating cache for project %s failed: %w", id, projectID, err)
	}
	return nil
}

// List clamps pageSize into [1, maxRoleBindingPageSize] before delegating
// to the repository's project-scoped keyset pagination.
func (s *RoleBindingService) List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.RoleBinding, string, error) {
	pageSize = clampPageSize(pageSize, defaultRoleBindingPageSize, maxRoleBindingPageSize)
	return s.bindings.List(ctx, projectID, pageSize, pageToken)
}

// ListByPrincipal returns the bindings that give principal a role in the
// Project (what AddGroupMember checks the caller already holds).
func (s *RoleBindingService) ListByPrincipal(ctx context.Context, projectID string, principal rbac.Principal) ([]rbac.RoleBinding, error) {
	return s.bindings.ListByPrincipal(ctx, projectID, principal)
}
