// Package organization implements Organization Service's business logic
// (organization-service-design.md): self-contained Organization/membership
// CRUD whose authorization is decided entirely by reading
// organization_members (ADR-0058) - unlike every other service in this
// repository, it holds no pkg/authz client and never calls IAM Authz's
// CheckPermission.
package organization

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/organizationrepo"
	"github.com/lon9/minerva/pkg/apipage"
)

// ErrNotMember is returned when a caller who is not a member of the target
// Organization at all attempts an operation that requires membership
// (GetOrganization, ListMembers) or ownership (AddMember, RemoveMember).
var ErrNotMember = errors.New("organization: caller is not a member of the organization")

// ErrNotOwner is returned when a caller who is a member, but not an owner,
// of the target Organization attempts AddMember/RemoveMember (design doc
// 3.1節: those require the owner role specifically).
var ErrNotOwner = errors.New("organization: caller is not an owner of the organization")

// memberGetter is the narrow subset of *organizationrepo.MemberRepository
// requireMembership/requireOwner need - satisfied by both Service's and
// MemberService's own (wider) repo interfaces.
type memberGetter interface {
	GetMember(ctx context.Context, organizationID, principalID string) (organizationrepo.Member, error)
}

// requireMembership resolves callerID's membership row in organizationID,
// translating organizationrepo.ErrNotFound into ErrNotMember (design doc
// 3.1節's GetOrganization/ListMembers guard) rather than leaking the
// repository's own not-found error.
func requireMembership(ctx context.Context, members memberGetter, organizationID, callerID string) (organizationrepo.Member, error) {
	m, err := members.GetMember(ctx, organizationID, callerID)
	if errors.Is(err, organizationrepo.ErrNotFound) {
		return organizationrepo.Member{}, ErrNotMember
	}
	if err != nil {
		return organizationrepo.Member{}, fmt.Errorf("organization: check membership: %w", err)
	}
	return m, nil
}

// requireOwner is requireMembership plus design doc 3.1節's stricter
// AddMember/RemoveMember guard: callerID must hold the "owner" role, not
// merely belong to the Organization.
func requireOwner(ctx context.Context, members memberGetter, organizationID, callerID string) error {
	m, err := requireMembership(ctx, members, organizationID, callerID)
	if err != nil {
		return err
	}
	if m.Role != roleOwner {
		return ErrNotOwner
	}
	return nil
}

// defaultPageSize/maxPageSize follow the same AIP-158 fallback/clamp policy
// as services/project's clampPageSize: a proto3 request with no page_size
// set decodes to 0, which would otherwise reach the repository's SQL
// `LIMIT $1` unclamped and return an empty page instead of a sensible
// default.
const (
	defaultPageSize = 50
	maxPageSize     = 200
)

func clampPageSize(pageSize int) int {
	return apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
}
