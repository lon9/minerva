package admin

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/db/repo"
)

// defaultGroupPageSize/maxGroupPageSize follow the same AIP-158
// fallback/clamp policy as UserService's page size constants.
const (
	defaultGroupPageSize = 50
	maxGroupPageSize     = 200
)

// groupStore is the subset of *repo.GroupRepository GroupService needs.
type groupStore interface {
	Create(ctx context.Context, projectID, name string) (string, error)
	GetByID(ctx context.Context, id string) (repo.Group, error)
	List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.Group, string, error)
	Delete(ctx context.Context, id string) error
	AffectedProjectIDs(ctx context.Context, groupID string) ([]string, error)
}

// GroupService implements IAM Admin's Group RPCs (iam_admin.proto):
// CreateGroup, GetGroup, ListGroups, DeleteGroup. AddGroupMember,
// RemoveGroupMember, and ListGroupMembers live on GroupMembershipService
// instead - it predates this type (see its doc comment) and already covers
// the L2 cache-invalidation hook that Delete also needs (design doc 6.5),
// shared here via invalidateProjects.
type GroupService struct {
	groups groupStore
	cache  effectivePermissionsInvalidator
}

func NewGroupService(groups groupStore, cache effectivePermissionsInvalidator) *GroupService {
	return &GroupService{groups: groups, cache: cache}
}

// Create inserts a Group row scoped to projectID and returns the full row.
func (s *GroupService) Create(ctx context.Context, projectID, name string) (repo.Group, error) {
	id, err := s.groups.Create(ctx, projectID, name)
	if err != nil {
		return repo.Group{}, err
	}
	return s.groups.GetByID(ctx, id)
}

func (s *GroupService) Get(ctx context.Context, id string) (repo.Group, error) {
	return s.groups.GetByID(ctx, id)
}

// List clamps pageSize into [1, maxGroupPageSize] before delegating to the
// repository's project-scoped keyset pagination.
func (s *GroupService) List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.Group, string, error) {
	pageSize = clampPageSize(pageSize, defaultGroupPageSize, maxGroupPageSize)
	return s.groups.List(ctx, projectID, pageSize, pageToken)
}

// Delete removes id's Group row and then invalidates the L2 cache of every
// project the deletion affects (design doc 6.5): losing a group changes the
// effective permissions of every principal that was (transitively) a
// member, the same as removing each of its members individually.
//
// AffectedProjectIDs is resolved before the row is deleted - it walks the
// group's own row and its ancestors, which Delete removes.
func (s *GroupService) Delete(ctx context.Context, id string) error {
	projectIDs, err := s.groups.AffectedProjectIDs(ctx, id)
	if err != nil {
		return fmt.Errorf("admin: resolving affected projects for group %s deletion failed: %w", id, err)
	}

	if err := s.groups.Delete(ctx, id); err != nil {
		return err
	}

	if err := invalidateProjects(ctx, s.cache, projectIDs); err != nil {
		return fmt.Errorf("admin: group %s deleted but invalidating cache failed: %w", id, err)
	}
	return nil
}
