package organization

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/organizationrepo"
	"github.com/lon9/minerva/pkg/requestid"
)

// organizationRepo is the subset of *organizationrepo.OrganizationRepository
// Service needs.
type organizationRepo interface {
	CreateWithOwner(ctx context.Context, id, name, createdBy string) (organizationrepo.Organization, error)
	Create(ctx context.Context, name, createdBy string) (organizationrepo.Organization, error)
	Get(ctx context.Context, id string) (organizationrepo.Organization, error)
	ListByIDs(ctx context.Context, ids []string, pageSize int, pageToken string) ([]organizationrepo.Organization, string, error)
	Delete(ctx context.Context, id string) error
}

// organizationMemberRepo is the subset of
// *organizationrepo.MemberRepository Service needs.
type organizationMemberRepo interface {
	memberGetter
	AddMember(ctx context.Context, organizationID, principalID, role string) (organizationrepo.Member, error)
	ListOrganizationIDsForPrincipal(ctx context.Context, principalID string) ([]string, error)
}

// ErrRequestIDTooLong rejects a request_id longer than requestid.MaxLength.
var ErrRequestIDTooLong = errors.New("organization: request_id is too long")

// Service implements OrganizationService's Organization-resource RPCs.
type Service struct {
	organizations organizationRepo
	members       organizationMemberRepo
}

func NewService(organizations organizationRepo, members organizationMemberRepo) *Service {
	return &Service{organizations: organizations, members: members}
}

// CreateOrganization creates a new Organization row and adds its creator to
// organization_members as owner in the same transaction-less two-step
// (design doc 3.1節: "作成者はorganization_membersにrole=ownerとして...insert
// される") - IAM is never involved (ADR-0058), so unlike Project Service's
// CreateProject there is no cross-service bootstrap ordering problem, only
// the ordinary risk of the second step failing after the first succeeded.
// That failure compensates by deleting the just-created Organization row
// (mirrors project_service.go's CreateProject exactly) rather than leaving
// an Organization behind with no owner at all.
//
// With a requestID the call is safe to retry: the id is derived from it, and a
// repeat returns the Organization to a caller who is still a member of it.
func (s *Service) CreateOrganization(ctx context.Context, name, createdBy, requestID string) (organizationrepo.Organization, error) {
	if requestID != "" {
		return s.createOnce(ctx, name, createdBy, requestID)
	}
	o, err := s.organizations.Create(ctx, name, createdBy)
	if err != nil {
		return organizationrepo.Organization{}, err
	}

	if _, err := s.members.AddMember(ctx, o.ID, createdBy, "owner"); err != nil {
		if delErr := s.organizations.Delete(ctx, o.ID); delErr != nil {
			return organizationrepo.Organization{}, fmt.Errorf("organization: add owner for new organization %s failed (%w) and compensating delete also failed: %w", o.ID, err, delErr)
		}
		return organizationrepo.Organization{}, fmt.Errorf("organization: add owner for new organization %s: %w", o.ID, err)
	}
	return o, nil
}

func (s *Service) createOnce(ctx context.Context, name, createdBy, requestID string) (organizationrepo.Organization, error) {
	if len(requestID) > requestid.MaxLength {
		return organizationrepo.Organization{}, ErrRequestIDTooLong
	}
	id := requestid.UUID("organization", createdBy, requestID)
	o, err := s.organizations.CreateWithOwner(ctx, id, name, createdBy)
	if errors.Is(err, organizationrepo.ErrOrganizationExists) {
		return s.GetOrganization(ctx, id, createdBy)
	}
	return o, err
}

// GetOrganization returns the Organization identified by id, requiring
// callerID to be one of its members (design doc 3.1節). Membership is
// checked before querying the Organization repository at all, so a
// non-member learns nothing about whether id even exists.
func (s *Service) GetOrganization(ctx context.Context, id, callerID string) (organizationrepo.Organization, error) {
	if _, err := requireMembership(ctx, s.members, id, callerID); err != nil {
		return organizationrepo.Organization{}, err
	}
	return s.organizations.Get(ctx, id)
}

// ListOrganizations returns only the Organizations callerID belongs to
// (design doc 3.1節: unlike Project Service's deliberately unfiltered
// ListProjects, Organization can carry billing/organizational information
// no non-member should see the existence of). Resolves membership first via
// MemberRepository.ListOrganizationIDsForPrincipal, then filters
// OrganizationRepository through ListByIDs.
func (s *Service) ListOrganizations(ctx context.Context, callerID string, pageSize int, pageToken string) ([]organizationrepo.Organization, string, error) {
	pageSize = clampPageSize(pageSize)
	ids, err := s.members.ListOrganizationIDsForPrincipal(ctx, callerID)
	if err != nil {
		return nil, "", fmt.Errorf("organization: list organization ids for principal %s: %w", callerID, err)
	}
	return s.organizations.ListByIDs(ctx, ids, pageSize, pageToken)
}
