package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

// serviceGroupNameSuffix turns a service name into its group's name
// ("build" -> "build-controllers", ADR-0098 Decision 1).
const serviceGroupNameSuffix = "-controllers"

// serviceGroupStore is the subset of *repo.GroupRepository ServiceGroupService
// needs to create a service's group.
type serviceGroupStore interface {
	EnsureByName(ctx context.Context, projectID, name string) (string, error)
}

// serviceGroupMembers is the subset of *GroupMembershipService
// ServiceGroupService needs; going through it keeps the L2 cache invalidation
// of every project whose RoleBindings name the group.
type serviceGroupMembers interface {
	AddMember(ctx context.Context, groupID string, member rbac.Principal) error
	RemoveMember(ctx context.Context, groupID string, member rbac.Principal) error
}

// ServiceGroupService manages the per-service groups (ADR-0098): one group per
// service in the internal Project, holding every trusted ServiceAccount that
// belongs to that service. The tenant Projects' self-granted RoleBindings name
// the group rather than a ServiceAccount, so adding a workload cluster's
// ServiceAccount to the group is all it takes to authorize it everywhere.
type ServiceGroupService struct {
	groups            serviceGroupStore
	members           serviceGroupMembers
	internalProjectID string
}

func NewServiceGroupService(groups serviceGroupStore, members serviceGroupMembers, internalProjectID string) *ServiceGroupService {
	return &ServiceGroupService{groups: groups, members: members, internalProjectID: internalProjectID}
}

// Ensure returns the id of service's group, creating it when absent, so grants,
// registrations and catalog pulls can arrive in any order (ADR-0098 Decision 5).
func (s *ServiceGroupService) Ensure(ctx context.Context, service string) (string, error) {
	if service == "" {
		return "", fmt.Errorf("admin: service group: service name must not be empty")
	}
	id, err := s.groups.EnsureByName(ctx, s.internalProjectID, service+serviceGroupNameSuffix)
	if err != nil {
		return "", fmt.Errorf("admin: ensure service group for %q: %w", service, err)
	}
	return id, nil
}

// Join makes serviceAccountID a member of service's group. Idempotent.
func (s *ServiceGroupService) Join(ctx context.Context, service, serviceAccountID string) error {
	groupID, err := s.Ensure(ctx, service)
	if err != nil {
		return err
	}
	if err := s.members.AddMember(ctx, groupID, rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: serviceAccountID}); err != nil {
		return fmt.Errorf("admin: add %s to the %q service group: %w", serviceAccountID, service, err)
	}
	return nil
}

// Leave removes serviceAccountID from service's group. Idempotent: not being a
// member is success.
func (s *ServiceGroupService) Leave(ctx context.Context, service, serviceAccountID string) error {
	groupID, err := s.Ensure(ctx, service)
	if err != nil {
		return err
	}
	err = s.members.RemoveMember(ctx, groupID, rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: serviceAccountID})
	if err != nil && !errors.Is(err, repo.ErrNotFound) {
		return fmt.Errorf("admin: remove %s from the %q service group: %w", serviceAccountID, service, err)
	}
	return nil
}
