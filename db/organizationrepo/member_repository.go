package organizationrepo

import (
	"context"
	"errors"
	"fmt"

	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jackc/pgx/v5"
)

// Member mirrors one row of the organization_members table
// (organization-service-design.md 4章). Role is either "owner" or "member"
// (the same CHECK constraint db/organization/migrations 000002 enforces).
type Member struct {
	OrganizationID string
	PrincipalID    string
	Role           string
	CreatedAt      time.Time
}

// ErrLastOwner is returned by RemoveMember when removing the given member
// would leave the Organization with no owner at all (design doc 3.1節:
// RemoveMember rejects removing an Organization's last owner).
var ErrLastOwner = errors.New("organizationrepo: cannot remove the last owner of an organization")

type MemberRepository struct {
	db querier
}

func NewMemberRepository(db querier) *MemberRepository {
	return &MemberRepository{db: db}
}

// ErrAlreadyMember is returned by AddMember when the principal is already a
// member of the organization.
var ErrAlreadyMember = errors.New("organizationrepo: already a member of the organization")

// pgUniqueViolation is PostgreSQL's unique_violation SQLSTATE.
const pgUniqueViolation = "23505"

// AddMember inserts a new organization_members row and returns it.
func (r *MemberRepository) AddMember(ctx context.Context, organizationID, principalID, role string) (Member, error) {
	var m Member
	err := r.db.QueryRow(ctx,
		`INSERT INTO organization_members (organization_id, principal_id, role)
		 VALUES ($1, $2, $3)
		 RETURNING organization_id, principal_id, role, created_at`,
		organizationID, principalID, role,
	).Scan(&m.OrganizationID, &m.PrincipalID, &m.Role, &m.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
		return Member{}, ErrAlreadyMember
	}
	if err != nil {
		return Member{}, fmt.Errorf("organizationrepo: add member: %w", err)
	}
	return m, nil
}

// EnsureMember idempotently makes principalID a member of organizationID
// with the given role: a no-op if the row already exists, an insert
// otherwise. Unlike AddMember, it never fails because organizationID
// currently has no owner - it is the bootstrap path used to seed a Platform
// Organization's very first member (services/organization.PlatformServer's
// EnsurePlatformOrganizationMembership, ADR-0058's 2026-09-25 追記 2件目),
// where the ordinary "caller must already be an owner" rule (enforced one
// layer up, in services/organization.Service) would be impossible to
// satisfy the first time.
func (r *MemberRepository) EnsureMember(ctx context.Context, organizationID, principalID, role string) error {
	_, err := r.db.Exec(ctx,
		`INSERT INTO organization_members (organization_id, principal_id, role)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (organization_id, principal_id) DO NOTHING`,
		organizationID, principalID, role,
	)
	if err != nil {
		return fmt.Errorf("organizationrepo: ensure member: %w", err)
	}
	return nil
}

// RemoveMember deletes the organization_members row identified by
// (organizationID, principalID). It returns ErrNotFound if no such member
// exists, and ErrLastOwner - without deleting anything - if the member is
// the Organization's only remaining owner (design doc 3.1節).
//
// The guard is expressed as a single conditional DELETE (the CTE's owner
// count and the DELETE's row match are evaluated within the same statement,
// so there is no separate check-then-delete race window against a
// concurrent AddMember/RemoveMember on this same organization_id).
func (r *MemberRepository) RemoveMember(ctx context.Context, organizationID, principalID string) error {
	tag, err := r.db.Exec(ctx,
		`DELETE FROM organization_members
		 WHERE organization_id = $1 AND principal_id = $2
		   AND (
		     role <> 'owner'
		     OR (SELECT count(*) FROM organization_members WHERE organization_id = $1 AND role = 'owner') > 1
		   )`,
		organizationID, principalID,
	)
	if err != nil {
		return fmt.Errorf("organizationrepo: remove member: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}

	m, err := r.GetMember(ctx, organizationID, principalID)
	if errors.Is(err, ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("organizationrepo: remove member: %w", err)
	}
	if m.Role == "owner" {
		return ErrLastOwner
	}
	// The member exists, is not an owner, yet the DELETE above matched no
	// row - not possible given the guard's condition, but surfaced rather
	// than silently reported as success.
	return fmt.Errorf("organizationrepo: remove member: delete matched no row for non-owner principal %s in organization %s", principalID, organizationID)
}

// GetMember returns the organization_members row for (organizationID,
// principalID), or ErrNotFound if principalID does not belong to
// organizationID. Used by the Service layer to decide whether a caller is an
// owner of an Organization (design doc 3.1節: AddMember/RemoveMember require
// the caller to be an owner; GetOrganization/ListMembers require the caller
// to be any member).
func (r *MemberRepository) GetMember(ctx context.Context, organizationID, principalID string) (Member, error) {
	var m Member
	err := r.db.QueryRow(ctx,
		`SELECT organization_id, principal_id, role, created_at
		 FROM organization_members WHERE organization_id = $1 AND principal_id = $2`,
		organizationID, principalID,
	).Scan(&m.OrganizationID, &m.PrincipalID, &m.Role, &m.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrNotFound
	}
	if err != nil {
		return Member{}, fmt.Errorf("get member: %w", err)
	}
	return m, nil
}

// IsMember reports whether principalID belongs to organizationID, regardless
// of role.
func (r *MemberRepository) IsMember(ctx context.Context, organizationID, principalID string) (bool, error) {
	var exists bool
	err := r.db.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM organization_members WHERE organization_id = $1 AND principal_id = $2)`,
		organizationID, principalID,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("organizationrepo: is member: %w", err)
	}
	return exists, nil
}

// ListMembers returns up to pageSize Members of organizationID, ordered by
// principal_id, starting after pageToken (the previous page's last
// principal_id, or "" for the first page).
func (r *MemberRepository) ListMembers(ctx context.Context, organizationID string, pageSize int, pageToken string) (members []Member, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx,
		`SELECT organization_id, principal_id, role, created_at FROM organization_members
		 WHERE organization_id = $1 AND ($3 = '' OR principal_id > $3)
		 ORDER BY principal_id LIMIT $2`,
		organizationID, pageSize, pageToken,
	)
	if err != nil {
		return nil, "", fmt.Errorf("organizationrepo: list members: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.OrganizationID, &m.PrincipalID, &m.Role, &m.CreatedAt); err != nil {
			return nil, "", fmt.Errorf("organizationrepo: scan member: %w", err)
		}
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("organizationrepo: list members: %w", err)
	}

	if len(members) == pageSize && pageSize > 0 {
		nextPageToken = members[len(members)-1].PrincipalID
	}
	return members, nextPageToken, nil
}

// ListOrganizationIDsForPrincipal returns every organization_id principalID
// belongs to, regardless of role. Used by the Service layer's
// ListOrganizations (design doc 3.1節) and by
// OrganizationPlatformAdminService.ListOrganizationIDsForPrincipal (design
// doc 3.2節, Phase 3) alike.
func (r *MemberRepository) ListOrganizationIDsForPrincipal(ctx context.Context, principalID string) ([]string, error) {
	rows, err := r.db.Query(ctx,
		`SELECT organization_id FROM organization_members WHERE principal_id = $1`,
		principalID,
	)
	if err != nil {
		return nil, fmt.Errorf("organizationrepo: list organization ids for principal: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("organizationrepo: scan organization id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("organizationrepo: list organization ids for principal: %w", err)
	}
	return ids, nil
}
