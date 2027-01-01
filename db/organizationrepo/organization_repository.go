package organizationrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Organization mirrors one row of the organizations table
// (organization-service-design.md 4章).
type Organization struct {
	ID        string
	Name      string
	CreatedBy string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type OrganizationRepository struct {
	db querier
}

func NewOrganizationRepository(db querier) *OrganizationRepository {
	return &OrganizationRepository{db: db}
}

// Create inserts a new organizations row and returns it, including the
// server-generated id/created_at/updated_at.
func (r *OrganizationRepository) Create(ctx context.Context, name, createdBy string) (Organization, error) {
	var o Organization
	err := r.db.QueryRow(ctx,
		`INSERT INTO organizations (name, created_by) VALUES ($1, $2)
		 RETURNING id, name, created_by, created_at, updated_at`,
		name, createdBy,
	).Scan(&o.ID, &o.Name, &o.CreatedBy, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		return Organization{}, fmt.Errorf("organizationrepo: create organization: %w", err)
	}
	return o, nil
}

// ErrOrganizationExists is returned by CreateWithOwner for an id already taken.
var ErrOrganizationExists = errors.New("organizationrepo: organization already exists")

// CreateWithOwner creates the Organization id and makes createdBy its owner in
// one statement, so that a request repeated after a failure never finds one
// without the other.
func (r *OrganizationRepository) CreateWithOwner(ctx context.Context, id, name, createdBy string) (Organization, error) {
	var o Organization
	err := r.db.QueryRow(ctx,
		`WITH created AS (
		   INSERT INTO organizations (id, name, created_by) VALUES ($1, $2, $3)
		   RETURNING id, name, created_by, created_at, updated_at
		 ), owner AS (
		   INSERT INTO organization_members (organization_id, principal_id, role)
		   SELECT id, created_by, 'owner' FROM created
		 )
		 SELECT id, name, created_by, created_at, updated_at FROM created`,
		id, name, createdBy,
	).Scan(&o.ID, &o.Name, &o.CreatedBy, &o.CreatedAt, &o.UpdatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
		return Organization{}, ErrOrganizationExists
	}
	if err != nil {
		return Organization{}, fmt.Errorf("organizationrepo: create organization with owner: %w", err)
	}
	return o, nil
}

func (r *OrganizationRepository) Get(ctx context.Context, id string) (Organization, error) {
	var o Organization
	err := r.db.QueryRow(ctx,
		`SELECT id, name, created_by, created_at, updated_at FROM organizations WHERE id = $1`,
		id,
	).Scan(&o.ID, &o.Name, &o.CreatedBy, &o.CreatedAt, &o.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Organization{}, ErrNotFound
	}
	if err != nil {
		return Organization{}, fmt.Errorf("organizationrepo: get organization: %w", err)
	}
	return o, nil
}

// List returns up to pageSize Organizations ordered by id, starting after
// pageToken (the previous page's last id, or "" for the first page). The
// returned nextPageToken is "" once the last page has been reached. Unlike
// projectrepo.List, this is not exposed as-is to the Service layer's
// ListOrganizations (design doc 3.1節 requires per-caller filtering); it
// exists as the building block ListByIDs below composes.
func (r *OrganizationRepository) List(ctx context.Context, pageSize int, pageToken string) (organizations []Organization, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, name, created_by, created_at, updated_at FROM organizations
		 WHERE $2 = '' OR id > $2::uuid ORDER BY id LIMIT $1`,
		pageSize, pageToken,
	)
	if err != nil {
		return nil, "", fmt.Errorf("organizationrepo: list organizations: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var o Organization
		if err := rows.Scan(&o.ID, &o.Name, &o.CreatedBy, &o.CreatedAt, &o.UpdatedAt); err != nil {
			return nil, "", fmt.Errorf("organizationrepo: scan organization: %w", err)
		}
		organizations = append(organizations, o)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("organizationrepo: list organizations: %w", err)
	}

	if len(organizations) == pageSize && pageSize > 0 {
		nextPageToken = organizations[len(organizations)-1].ID
	}
	return organizations, nextPageToken, nil
}

// Delete removes the organizations row identified by id. Its members are
// removed automatically by ON DELETE CASCADE (db/organization/migrations
// 000002). Not exposed via any public RPC in v1 (design doc 8章's
// DeleteOrganization is future scope, ADR-0058 Decision 7); this exists only
// for Service.CreateOrganization's compensating rollback when granting the
// creator owner membership fails, mirroring project_service.go's
// CreateProject/projectrepo.Delete pattern.
func (r *OrganizationRepository) Delete(ctx context.Context, id string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM organizations WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("organizationrepo: delete organization: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListByIDs is List restricted to the given ids (design doc 3.1節:
// ListOrganizations returns only the Organizations the caller belongs to).
// The Service layer resolves ids from
// MemberRepository.ListOrganizationIDsForPrincipal and passes them here,
// keeping this repository ignorant of organization_members. An empty ids
// returns an empty page rather than every row - it never means "no filter".
func (r *OrganizationRepository) ListByIDs(ctx context.Context, ids []string, pageSize int, pageToken string) (organizations []Organization, nextPageToken string, err error) {
	if len(ids) == 0 {
		return nil, "", nil
	}

	rows, err := r.db.Query(ctx,
		`SELECT id, name, created_by, created_at, updated_at FROM organizations
		 WHERE id = ANY($3::uuid[]) AND ($2 = '' OR id > $2::uuid) ORDER BY id LIMIT $1`,
		pageSize, pageToken, ids,
	)
	if err != nil {
		return nil, "", fmt.Errorf("organizationrepo: list organizations by ids: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var o Organization
		if err := rows.Scan(&o.ID, &o.Name, &o.CreatedBy, &o.CreatedAt, &o.UpdatedAt); err != nil {
			return nil, "", fmt.Errorf("organizationrepo: scan organization: %w", err)
		}
		organizations = append(organizations, o)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("organizationrepo: list organizations by ids: %w", err)
	}

	if len(organizations) == pageSize && pageSize > 0 {
		nextPageToken = organizations[len(organizations)-1].ID
	}
	return organizations, nextPageToken, nil
}
