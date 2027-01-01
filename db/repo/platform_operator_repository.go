package repo

import (
	"context"
	"fmt"
)

// PlatformOperatorRepository backs IsPlatformOperator (design doc 10.3): a
// judgment fully independent of the Tenant RBAC engine (roles/
// role_bindings/permissions, ADR-0017), so it never goes through
// IamAuthzService.CheckPermission.
type PlatformOperatorRepository struct {
	db querier
}

func NewPlatformOperatorRepository(db querier) *PlatformOperatorRepository {
	return &PlatformOperatorRepository{db: db}
}

// IsOperator reports whether userID is a registered Platform Operator.
func (r *PlatformOperatorRepository) IsOperator(ctx context.Context, userID string) (bool, error) {
	var exists bool
	err := r.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM platform_operators WHERE user_id = $1)`, userID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("repo: check platform operator: %w", err)
	}
	return exists, nil
}

// Register idempotently grants userID the (Phase1-only) "operator" role
// (design doc 10.2/10.4). Used by the bootstrap login flow, which calls it
// on every matching login rather than tracking "already registered" itself.
func (r *PlatformOperatorRepository) Register(ctx context.Context, userID string) error {
	_, err := r.db.Exec(ctx, `INSERT INTO platform_operators (user_id) VALUES ($1) ON CONFLICT (user_id) DO NOTHING`, userID)
	if err != nil {
		return fmt.Errorf("repo: register platform operator: %w", err)
	}
	return nil
}

// RegisterBootstrap registers userID as a Platform Operator only while no other
// Operator exists, and reports whether userID is an Operator afterwards. The
// bootstrap email is a claim an IdP makes, so it may seed the first Operator but
// must not mint another one once any exists (CF-05); a repeat login by the
// existing bootstrap Operator stays a no-op that reports true.
func (r *PlatformOperatorRepository) RegisterBootstrap(ctx context.Context, userID string) (bool, error) {
	_, err := r.db.Exec(ctx,
		`INSERT INTO platform_operators (user_id)
		 SELECT $1 WHERE NOT EXISTS (SELECT 1 FROM platform_operators)
		 ON CONFLICT (user_id) DO NOTHING`, userID)
	if err != nil {
		return false, fmt.Errorf("repo: register bootstrap platform operator: %w", err)
	}
	return r.IsOperator(ctx, userID)
}

// Revoke removes userID's Platform Operator membership. Like Register, it is
// idempotent - revoking a user who was never (or is no longer) registered is
// a no-op rather than an error, since the caller (PlatformOperatorService.
// Revoke) already enforces the "can't revoke the last operator" invariant
// itself via Count, and a plain DELETE affecting zero rows is not a failure
// worth surfacing here (ADR-0023 task 5).
func (r *PlatformOperatorRepository) Revoke(ctx context.Context, userID string) error {
	_, err := r.db.Exec(ctx, `DELETE FROM platform_operators WHERE user_id = $1`, userID)
	if err != nil {
		return fmt.Errorf("repo: revoke platform operator: %w", err)
	}
	return nil
}

// Count reports the number of registered Platform Operators - used by
// PlatformOperatorService.Revoke to refuse an operation that would leave
// zero (ADR-0023 Risks: re-bootstrapping requires a deploy-config change).
func (r *PlatformOperatorRepository) Count(ctx context.Context) (int, error) {
	var count int
	if err := r.db.QueryRow(ctx, `SELECT COUNT(*) FROM platform_operators`).Scan(&count); err != nil {
		return 0, fmt.Errorf("repo: count platform operators: %w", err)
	}
	return count, nil
}

// List returns up to pageSize registered Platform Operators' user ids,
// ordered by user_id, starting after pageToken (the previous page's last
// id, or "" for the first page) - same keyset pagination convention as
// ProjectAccessRequestRepository.ListByProject.
func (r *PlatformOperatorRepository) List(ctx context.Context, pageSize int, pageToken string) (userIDs []string, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx,
		`SELECT user_id FROM platform_operators WHERE ($2 = '' OR user_id > $2::uuid) ORDER BY user_id LIMIT $1`,
		pageSize, pageToken,
	)
	if err != nil {
		return nil, "", fmt.Errorf("repo: list platform operators: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, "", fmt.Errorf("repo: scan platform operator: %w", err)
		}
		userIDs = append(userIDs, id)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("repo: list platform operators: %w", err)
	}

	if len(userIDs) == pageSize && pageSize > 0 {
		nextPageToken = userIDs[len(userIDs)-1]
	}
	return userIDs, nextPageToken, nil
}
