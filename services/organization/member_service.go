package organization

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/organizationrepo"
)

// memberRepo is the subset of *organizationrepo.MemberRepository
// MemberService needs.
type memberRepo interface {
	memberGetter
	AddMember(ctx context.Context, organizationID, principalID, role string) (organizationrepo.Member, error)
	RemoveMember(ctx context.Context, organizationID, principalID string) error
	ListMembers(ctx context.Context, organizationID string, pageSize int, pageToken string) ([]organizationrepo.Member, string, error)
}

// MemberService implements OrganizationService's membership RPCs
// (AddMember/RemoveMember/ListMembers), split out from Service the same way
// services/project separates Service (Project) from EnvironmentService.
type MemberService struct {
	members memberRepo
	access  accessRemover
	users   userChecker
}

// accessRemover removes a principal's access from the Projects of an
// Organization (IamPlatformAdminService.RemovePrincipalFromOrganization).
type accessRemover interface {
	RemovePrincipalAccess(ctx context.Context, organizationID, principalID string) error
}

// ErrAccessRemovalFailed means the member was excluded but removing their
// RoleBindings from the Organization's Projects failed. The caller retries
// RemoveMember, which is idempotent and removes what is left (ADR-0139).
var ErrAccessRemovalFailed = errors.New("organization: member excluded but removing their project access failed; retry")

// roleOwner is the role that may change an Organization and its members.
const roleOwner = "owner"

// userChecker reports whether a principal id belongs to an IAM User
// (IamPlatformAdminService.CheckUser).
type userChecker interface {
	IsUser(ctx context.Context, principalID string) (bool, error)
}

// ErrOwnerNotUser means the principal to be added as owner is not a User. Every
// owner-only operation requires a User caller, so an Organization whose
// remaining owner were a ServiceAccount could not be changed again.
var ErrOwnerNotUser = errors.New("organization: only a user can be an owner")

// ErrOwnerCheckUnavailable means an owner could not be checked, so none was added.
var ErrOwnerCheckUnavailable = errors.New("organization: cannot check that the new owner is a user; retry")

// WithUserChecker makes AddMember accept an owner that c reports to be a User.
// Without it no owner is added.
func WithUserChecker(c userChecker) MemberOption {
	return func(s *MemberService) { s.users = c }
}

// MemberOption configures optional MemberService dependencies.
type MemberOption func(*MemberService)

// WithAccessRemover makes RemoveMember also remove the excluded member's access
// from the Organization's Projects (ADR-0139).
func WithAccessRemover(a accessRemover) MemberOption {
	return func(s *MemberService) { s.access = a }
}

func NewMemberService(members memberRepo, opts ...MemberOption) *MemberService {
	s := &MemberService{members: members}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// AddMember adds principalID to organizationID with the given role,
// requiring callerID to already be an owner of organizationID (design doc
// 3.1節).
func (s *MemberService) AddMember(ctx context.Context, organizationID, callerID, principalID, role string) (organizationrepo.Member, error) {
	if err := requireOwner(ctx, s.members, organizationID, callerID); err != nil {
		return organizationrepo.Member{}, err
	}
	if role == roleOwner {
		if err := s.requireUser(ctx, principalID); err != nil {
			return organizationrepo.Member{}, err
		}
	}
	return s.members.AddMember(ctx, organizationID, principalID, role)
}

func (s *MemberService) requireUser(ctx context.Context, principalID string) error {
	if s.users == nil {
		return ErrOwnerCheckUnavailable
	}
	ok, err := s.users.IsUser(ctx, principalID)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrOwnerCheckUnavailable, err)
	}
	if !ok {
		return ErrOwnerNotUser
	}
	return nil
}

// RemoveMember removes principalID from organizationID, requiring callerID
// to be an owner of organizationID (design doc 3.1節). The repository's own
// organizationrepo.ErrLastOwner guard - refusing to remove an Organization's
// only remaining owner - is left untranslated: it is as meaningful to a
// caller of this Service method as it is to a direct repository caller.
func (s *MemberService) RemoveMember(ctx context.Context, organizationID, callerID, principalID string) error {
	if err := requireOwner(ctx, s.members, organizationID, callerID); err != nil {
		return err
	}
	err := s.members.RemoveMember(ctx, organizationID, principalID)
	switch {
	case err == nil:
	case errors.Is(err, organizationrepo.ErrNotFound) && s.access != nil:
		// Already excluded - a retry after the access removal failed. Run it again.
	default:
		return err
	}
	if s.access == nil {
		return nil
	}
	if err := s.access.RemovePrincipalAccess(ctx, organizationID, principalID); err != nil {
		return fmt.Errorf("%w: %v", ErrAccessRemovalFailed, err)
	}
	return nil
}

// ListMembers returns organizationID's members, requiring callerID to be any
// member of it - owner or plain member alike (design doc 3.1節, unlike
// AddMember/RemoveMember's stricter owner-only requirement).
func (s *MemberService) ListMembers(ctx context.Context, organizationID, callerID string, pageSize int, pageToken string) ([]organizationrepo.Member, string, error) {
	if _, err := requireMembership(ctx, s.members, organizationID, callerID); err != nil {
		return nil, "", err
	}
	pageSize = clampPageSize(pageSize)
	return s.members.ListMembers(ctx, organizationID, pageSize, pageToken)
}
