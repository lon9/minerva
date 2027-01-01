package authz

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

// Project lifecycle states as stored in project_states (ADR-0090).
const (
	projectStateDeleteRequested = "DELETE_REQUESTED"
	projectStateDeleted         = "DELETED"

	// permissionProjectDelete is kept during DELETE_REQUESTED so a Project
	// admin can still undelete it (ADR-0074).
	permissionProjectDelete = "project.projects.delete"
)

// projectStateGetter is the subset of *repo.ProjectStateRepository the
// masking needs. A Project with no recorded state is ACTIVE.
type projectStateGetter interface {
	Get(ctx context.Context, projectID string) (repo.ProjectState, error)
}

// WithProjectStates makes L3 (cache-miss) resolution mask a Project's
// effective permissions by its lifecycle state (ADR-0090): DELETE_REQUESTED
// keeps only reader-tier permissions plus project.projects.delete, and
// DELETED grants nothing. DELETING is deliberately not masked: the cascade
// runs services in dependency order and every one of them depends on IAM, so
// a dependent (e.g. a Build's finalizer deleting its registry tag) must keep
// the permissions it was granted until IAM's own stage removes the Project's
// RoleBindings (ADR-0074). The masked set is what L2 caches, so a state
// change takes effect once IAM Admin invalidates the Project (and L1's short
// TTL expires). Without this option no state is consulted.
func WithProjectStates(states projectStateGetter) Option {
	return func(s *Service) { s.projectStates = states }
}

// applyProjectState restricts effective according to projectID's lifecycle
// state. It is called only on the L3 path, so the state costs one lookup per
// cache miss, never per authorization check. A failed lookup fails closed.
func (s *Service) applyProjectState(ctx context.Context, projectID string, effective rbac.PermissionSet) (rbac.PermissionSet, error) {
	if s.projectStates == nil {
		return effective, nil
	}
	st, err := s.projectStates.Get(ctx, projectID)
	if errors.Is(err, repo.ErrNotFound) {
		return effective, nil
	}
	if err != nil {
		return rbac.PermissionSet{}, fmt.Errorf("authz: read project state: %w", err)
	}

	switch st.State {
	case projectStateDeleted:
		return rbac.NewPermissionSet(), nil
	case projectStateDeleteRequested:
		catalog, err := s.loadCatalog(ctx)
		if err != nil {
			return rbac.PermissionSet{}, err
		}
		allowed := catalog.PermissionSetForTier(rbac.TierReader)
		if keep, err := catalog.ToPermissionSet([]string{permissionProjectDelete}); err == nil {
			allowed = allowed.Or(keep)
		}
		return effective.And(allowed), nil
	default:
		return effective, nil
	}
}
