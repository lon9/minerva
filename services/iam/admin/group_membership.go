package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/pkg/rbac"
)

// groupMembershipWriter is the subset of *repo.GroupRepository
// GroupMembershipService needs: the two membership writes plus
// AffectedProjectIDs, which resolves every project a groupID membership
// change can affect (groupID's own project_id, plus every ancestor group's
// project_id - nested groups are not required to share a project_id).
type groupMembershipWriter interface {
	AddMember(ctx context.Context, groupID string, member rbac.Principal) error
	RemoveMember(ctx context.Context, groupID string, member rbac.Principal) error
	AffectedProjectIDs(ctx context.Context, groupID string) ([]string, error)
	ListMembers(ctx context.Context, groupID string) ([]rbac.Principal, error)
}

// defaultGroupMemberPageSize/maxGroupMemberPageSize follow the same AIP-158
// fallback/clamp policy as UserService's page size constants.
const (
	defaultGroupMemberPageSize = 50
	maxGroupMemberPageSize     = 200
)

// GroupMembershipService wraps repo.GroupRepository's group_members writes
// with L2 (Valkey) cache invalidation (design doc 6.5): adding or removing a
// group member bulk-deletes iam:effective_perms:{project_id}:* for every
// project the change could affect, immediately after the write commits.
//
// See RoleBindingService's doc comment for why this exists ahead of the
// full Phase 5 CRUD surface.
type GroupMembershipService struct {
	groups groupMembershipWriter
	cache  effectivePermissionsInvalidator
}

func NewGroupMembershipService(groups groupMembershipWriter, cache effectivePermissionsInvalidator) *GroupMembershipService {
	return &GroupMembershipService{groups: groups, cache: cache}
}

// AddMember adds member to groupID and then invalidates every affected
// project's L2 cache.
func (s *GroupMembershipService) AddMember(ctx context.Context, groupID string, member rbac.Principal) error {
	if err := s.groups.AddMember(ctx, groupID, member); err != nil {
		return err
	}
	return s.invalidateAffectedProjects(ctx, groupID)
}

// RemoveMember removes member from groupID and then invalidates every
// affected project's L2 cache.
func (s *GroupMembershipService) RemoveMember(ctx context.Context, groupID string, member rbac.Principal) error {
	if err := s.groups.RemoveMember(ctx, groupID, member); err != nil {
		return err
	}
	return s.invalidateAffectedProjects(ctx, groupID)
}

// ListMembers returns a page of groupID's direct members. The repository
// call itself is unpaginated (design doc scope - see groupMembershipWriter),
// so pagination is applied here as a plain offset over its full result,
// encoded as page_token via encodeOffsetPageToken/decodeOffsetPageToken.
func (s *GroupMembershipService) ListMembers(ctx context.Context, groupID string, pageSize int, pageToken string) ([]rbac.Principal, string, error) {
	members, err := s.groups.ListMembers(ctx, groupID)
	if err != nil {
		return nil, "", err
	}

	offset, err := decodeOffsetPageToken(pageToken)
	if err != nil {
		return nil, "", err
	}
	if offset > len(members) {
		offset = len(members)
	}

	pageSize = clampPageSize(pageSize, defaultGroupMemberPageSize, maxGroupMemberPageSize)
	end := min(offset+pageSize, len(members))

	var nextPageToken string
	if end < len(members) {
		nextPageToken = encodeOffsetPageToken(end)
	}
	return members[offset:end], nextPageToken, nil
}

// invalidateAffectedProjects invalidates every project AffectedProjectIDs
// returns for groupID.
func (s *GroupMembershipService) invalidateAffectedProjects(ctx context.Context, groupID string) error {
	projectIDs, err := s.groups.AffectedProjectIDs(ctx, groupID)
	if err != nil {
		return fmt.Errorf("admin: group %s membership changed but resolving affected projects for cache invalidation failed: %w", groupID, err)
	}

	if err := invalidateProjects(ctx, s.cache, projectIDs); err != nil {
		return fmt.Errorf("admin: group %s membership changed but invalidating cache failed: %w", groupID, err)
	}
	return nil
}

// invalidateProjects invalidates the L2 cache of every project in
// projectIDs. Every project is attempted even if an earlier one fails -
// each is an independent cache entry, so one Valkey error should not leave
// the others stale too - and every failure is joined into a single
// returned error (design doc 6.5: a swallowed invalidation failure has no
// TTL to eventually correct itself). Shared by every write that can affect
// more than one project's effective permissions in one call (group
// membership changes, group deletion).
func invalidateProjects(ctx context.Context, cache effectivePermissionsInvalidator, projectIDs []string) error {
	var errs []error
	for _, projectID := range projectIDs {
		if err := cache.InvalidateProject(ctx, projectID); err != nil {
			errs = append(errs, fmt.Errorf("invalidate project %s: %w", projectID, err))
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}
