package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrWorkloadIdentityBindingAlreadyExists is returned by
// WorkloadIdentityBindingRepository.Create when (issuer, subject) is already
// bound (migration 000020's UNIQUE constraint).
var ErrWorkloadIdentityBindingAlreadyExists = errors.New("repo: workload identity binding already exists")

const workloadIdentityBindingsUniqueConstraint = "workload_identity_bindings_issuer_subject_key"

// WorkloadIdentityBinding mirrors one row of workload_identity_bindings
// (ADR-0063). HydraGrantID is nil until the Hydra JWT Bearer trust
// relationship for (Issuer, Subject) has been registered (ADR-0067).
type WorkloadIdentityBinding struct {
	ID               string
	ServiceAccountID string
	Issuer           string
	Subject          string
	Audience         string
	HydraGrantID     *string
	CreatedAt        time.Time
}

type WorkloadIdentityBindingRepository struct {
	db querier
}

func NewWorkloadIdentityBindingRepository(db querier) *WorkloadIdentityBindingRepository {
	return &WorkloadIdentityBindingRepository{db: db}
}

const workloadIdentityBindingColumns = `id, service_account_id, issuer, subject, audience, hydra_grant_id, created_at`

func scanWorkloadIdentityBinding(row pgx.Row) (WorkloadIdentityBinding, error) {
	var b WorkloadIdentityBinding
	err := row.Scan(&b.ID, &b.ServiceAccountID, &b.Issuer, &b.Subject, &b.Audience, &b.HydraGrantID, &b.CreatedAt)
	return b, err
}

func (r *WorkloadIdentityBindingRepository) Create(ctx context.Context, serviceAccountID, issuer, subject, audience string) (WorkloadIdentityBinding, error) {
	b, err := scanWorkloadIdentityBinding(r.db.QueryRow(ctx,
		`INSERT INTO workload_identity_bindings (service_account_id, issuer, subject, audience)
		 VALUES ($1, $2, $3, $4) RETURNING `+workloadIdentityBindingColumns,
		serviceAccountID, issuer, subject, audience,
	))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgerrcode.UniqueViolation && pgErr.ConstraintName == workloadIdentityBindingsUniqueConstraint {
			return WorkloadIdentityBinding{}, fmt.Errorf("repo: create workload identity binding: %w", ErrWorkloadIdentityBindingAlreadyExists)
		}
		return WorkloadIdentityBinding{}, fmt.Errorf("repo: create workload identity binding: %w", err)
	}
	return b, nil
}

func (r *WorkloadIdentityBindingRepository) GetByID(ctx context.Context, id string) (WorkloadIdentityBinding, error) {
	b, err := scanWorkloadIdentityBinding(r.db.QueryRow(ctx,
		`SELECT `+workloadIdentityBindingColumns+` FROM workload_identity_bindings WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkloadIdentityBinding{}, ErrNotFound
	}
	if err != nil {
		return WorkloadIdentityBinding{}, fmt.Errorf("repo: get workload identity binding: %w", err)
	}
	return b, nil
}

// GetByIssuerSubject is the token exchange's lookup key.
func (r *WorkloadIdentityBindingRepository) GetByIssuerSubject(ctx context.Context, issuer, subject string) (WorkloadIdentityBinding, error) {
	b, err := scanWorkloadIdentityBinding(r.db.QueryRow(ctx,
		`SELECT `+workloadIdentityBindingColumns+` FROM workload_identity_bindings WHERE issuer = $1 AND subject = $2`,
		issuer, subject))
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkloadIdentityBinding{}, ErrNotFound
	}
	if err != nil {
		return WorkloadIdentityBinding{}, fmt.Errorf("repo: get workload identity binding by issuer/subject: %w", err)
	}
	return b, nil
}

func (r *WorkloadIdentityBindingRepository) ListByServiceAccount(ctx context.Context, serviceAccountID string) ([]WorkloadIdentityBinding, error) {
	return r.list(ctx, "list workload identity bindings",
		`SELECT `+workloadIdentityBindingColumns+` FROM workload_identity_bindings
		 WHERE service_account_id = $1 ORDER BY id`, serviceAccountID)
}

// ListByProject returns every binding of the Project's ServiceAccounts.
func (r *WorkloadIdentityBindingRepository) ListByProject(ctx context.Context, projectID string) ([]WorkloadIdentityBinding, error) {
	return r.list(ctx, "list workload identity bindings by project",
		`SELECT `+workloadIdentityBindingColumns+` FROM workload_identity_bindings
		 WHERE service_account_id IN (SELECT id FROM service_accounts WHERE project_id = $1) ORDER BY id`, projectID)
}

// ListByIssuer returns every binding for issuer. Hydra's trust grants must
// cover exactly these subjects, so the trust synchronizer reads them all.
func (r *WorkloadIdentityBindingRepository) ListByIssuer(ctx context.Context, issuer string) ([]WorkloadIdentityBinding, error) {
	return r.list(ctx, "list workload identity bindings by issuer",
		`SELECT `+workloadIdentityBindingColumns+` FROM workload_identity_bindings
		 WHERE issuer = $1 ORDER BY id`, issuer)
}

func (r *WorkloadIdentityBindingRepository) list(ctx context.Context, op, query string, args ...any) ([]WorkloadIdentityBinding, error) {
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("repo: %s: %w", op, err)
	}
	defer rows.Close()

	var out []WorkloadIdentityBinding
	for rows.Next() {
		b, err := scanWorkloadIdentityBinding(rows)
		if err != nil {
			return nil, fmt.Errorf("repo: scan workload identity binding: %w", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: %s: %w", op, err)
	}
	return out, nil
}

func (r *WorkloadIdentityBindingRepository) SetHydraGrantID(ctx context.Context, id, grantID string) error {
	tag, err := r.db.Exec(ctx, `UPDATE workload_identity_bindings SET hydra_grant_id = $1 WHERE id = $2`, grantID, id)
	if err != nil {
		return fmt.Errorf("repo: set workload identity binding hydra grant id: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *WorkloadIdentityBindingRepository) Delete(ctx context.Context, id string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM workload_identity_bindings WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("repo: delete workload identity binding: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
