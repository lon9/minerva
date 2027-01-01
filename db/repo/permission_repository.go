package repo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/pkg/rbac"
)

// PermissionRepository is the data-access primitive over the permissions
// table. bit_index auto-assignment and idempotent registration semantics
// (design doc 9, RegisterPermission) are built on top of Create in Phase 3;
// this repository only does the raw insert/list.
type PermissionRepository struct {
	db querier
}

func NewPermissionRepository(db querier) *PermissionRepository {
	return &PermissionRepository{db: db}
}

// Create inserts a new permissions row with an explicit bit_index and tier
// (ADR-0029).
func (r *PermissionRepository) Create(ctx context.Context, service, permissionKey string, bitIndex int, tier rbac.Tier) (string, error) {
	var id string
	err := r.db.QueryRow(ctx,
		`INSERT INTO permissions (service, permission_key, bit_index, tier) VALUES ($1, $2, $3, $4) RETURNING id`,
		service, permissionKey, bitIndex, tier.String(),
	).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("repo: create permission: %w", err)
	}
	return id, nil
}

// GetBitIndex returns the bit_index already assigned to (service,
// permissionKey), if any (deprecated or not). ok is false when no such
// permission has been registered yet.
func (r *PermissionRepository) GetBitIndex(ctx context.Context, service, permissionKey string) (bitIndex int, ok bool, err error) {
	err = r.db.QueryRow(ctx,
		`SELECT bit_index FROM permissions WHERE service = $1 AND permission_key = $2`,
		service, permissionKey,
	).Scan(&bitIndex)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("repo: get permission bit_index: %w", err)
	}
	return bitIndex, true, nil
}

// GetTier returns the tier currently assigned to (service, permissionKey).
// ok is false when no such permission has been registered yet.
func (r *PermissionRepository) GetTier(ctx context.Context, service, permissionKey string) (tier rbac.Tier, ok bool, err error) {
	var tierStr string
	err = r.db.QueryRow(ctx,
		`SELECT tier FROM permissions WHERE service = $1 AND permission_key = $2`,
		service, permissionKey,
	).Scan(&tierStr)
	if errors.Is(err, pgx.ErrNoRows) {
		return rbac.TierUnspecified, false, nil
	}
	if err != nil {
		return rbac.TierUnspecified, false, fmt.Errorf("repo: get permission tier: %w", err)
	}
	tier, _ = rbac.ParseTier(tierStr)
	return tier, true, nil
}

// UpdateTier changes the tier of an already-registered (service,
// permissionKey) - bit_index is never touched (design doc 9: never
// reassigned once allocated). Re-registering a permission_key with a
// different tier than it was originally given (e.g. a service reclassifying
// one of its own keys) uses this rather than Create.
func (r *PermissionRepository) UpdateTier(ctx context.Context, service, permissionKey string, tier rbac.Tier) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE permissions SET tier = $1 WHERE service = $2 AND permission_key = $3`,
		tier.String(), service, permissionKey,
	)
	if err != nil {
		return fmt.Errorf("repo: update permission tier: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// NextBitIndex returns the bit_index to assign to the next newly registered
// permission: one past the highest bit_index ever assigned. It considers
// deprecated permissions too, since bit_index is never reused (design doc 9)
// - a stale cached bitmask must never come to mean a different permission.
func (r *PermissionRepository) NextBitIndex(ctx context.Context) (int, error) {
	var maxBitIndex *int
	if err := r.db.QueryRow(ctx, `SELECT MAX(bit_index) FROM permissions`).Scan(&maxBitIndex); err != nil {
		return 0, fmt.Errorf("repo: next bit index: %w", err)
	}
	if maxBitIndex == nil {
		return 0, nil
	}
	return *maxBitIndex + 1, nil
}

// List returns every non-deprecated permission as a rbac.CatalogEntry,
// ready to build a rbac.Catalog from.
func (r *PermissionRepository) List(ctx context.Context) ([]rbac.CatalogEntry, error) {
	rows, err := r.db.Query(ctx, `SELECT service, permission_key, bit_index, tier FROM permissions WHERE NOT deprecated ORDER BY bit_index`)
	if err != nil {
		return nil, fmt.Errorf("repo: list permissions: %w", err)
	}
	defer rows.Close()

	var entries []rbac.CatalogEntry
	for rows.Next() {
		var e rbac.CatalogEntry
		var tierStr string
		if err := rows.Scan(&e.Service, &e.PermissionKey, &e.BitIndex, &tierStr); err != nil {
			return nil, fmt.Errorf("repo: scan permission: %w", err)
		}
		e.Tier, _ = rbac.ParseTier(tierStr)
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: list permissions: %w", err)
	}
	return entries, nil
}
