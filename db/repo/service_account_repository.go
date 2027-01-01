package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/lon9/minerva/pkg/managedlabel"
)

// ServiceAccount mirrors one row of the service_accounts table (design doc
// 5). ServiceAccounts are Project-owned resources, unlike Users. HydraClientID
// comes from the account's hydra_client_credentials_bindings row (ADR-0063
// Decision 4) and is nil when the account has no static client_credentials
// client: either it is not provisioned yet (design doc 7, done by the
// services/iam/admin layer via SetHydraClientID) or the account authenticates
// only through a WorkloadIdentityBinding.
type ServiceAccount struct {
	ID            string
	ProjectID     string
	Name          string
	HydraClientID *string
	CreatedAt     time.Time
	// Labels holds the reserved paas.dev/managed-by label (ADR-0180).
	Labels map[string]string
}

// serviceAccountColumns/serviceAccountFrom select a ServiceAccount together
// with its optional client_credentials binding. The LEFT JOIN is 1:0..1
// because hydra_client_credentials_bindings.service_account_id is its primary
// key, so it never duplicates a service_accounts row.
const (
	serviceAccountColumns = `sa.id, sa.project_id, sa.name, b.hydra_client_id, sa.created_at, sa.labels`
	serviceAccountFrom    = `service_accounts sa
		LEFT JOIN hydra_client_credentials_bindings b ON b.service_account_id = sa.id`
)

type ServiceAccountRepository struct {
	db querier
}

func NewServiceAccountRepository(db querier) *ServiceAccountRepository {
	return &ServiceAccountRepository{db: db}
}

func (r *ServiceAccountRepository) Create(ctx context.Context, projectID, name string) (string, error) {
	return r.CreateWithLabels(ctx, projectID, name, nil)
}

// CreateWithLabels is Create for an account that carries labels.
func (r *ServiceAccountRepository) CreateWithLabels(ctx context.Context, projectID, name string, labels map[string]string) (string, error) {
	var id string
	err := r.db.QueryRow(ctx,
		`INSERT INTO service_accounts (project_id, name, labels) VALUES ($1, $2, $3) RETURNING id`,
		projectID, name, managedlabel.OrEmpty(labels),
	).Scan(&id)
	if err != nil {
		return "", serviceAccountCreateError("create service account", err)
	}
	return id, nil
}

// serviceAccountNameConstraint is the UNIQUE (project_id, name) of
// 000005_create_service_accounts.up.sql.
const serviceAccountNameConstraint = "service_accounts_project_id_name_key"

// serviceAccountCreateError reports a taken name as ErrServiceAccountAlreadyExists.
func serviceAccountCreateError(op string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgerrcode.UniqueViolation && pgErr.ConstraintName == serviceAccountNameConstraint {
		return fmt.Errorf("repo: %s: %w", op, ErrServiceAccountAlreadyExists)
	}
	return fmt.Errorf("repo: %s: %w", op, err)
}

// CreateProvisioning is Create for an account whose Hydra client is about to be
// provisioned. It flags the row (provisioning_started_at) until SetHydraClientID
// stores the client_id, so a row left behind by a process that stopped in
// between can be told apart from one made without credentials.
func (r *ServiceAccountRepository) CreateProvisioning(ctx context.Context, projectID, name string) (string, error) {
	var id string
	err := r.db.QueryRow(ctx,
		`INSERT INTO service_accounts (project_id, name, provisioning_started_at) VALUES ($1, $2, now()) RETURNING id`,
		projectID, name,
	).Scan(&id)
	if err != nil {
		return "", serviceAccountCreateError("create provisioning service account", err)
	}
	return id, nil
}

// ListStaleProvisioning returns up to limit accounts still flagged as
// provisioning since before the cutoff, oldest first.
func (r *ServiceAccountRepository) ListStaleProvisioning(ctx context.Context, before time.Time, limit int) ([]ServiceAccount, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+serviceAccountColumns+` FROM `+serviceAccountFrom+`
		 WHERE sa.provisioning_started_at IS NOT NULL AND sa.provisioning_started_at < $1
		 ORDER BY sa.provisioning_started_at LIMIT $2`,
		before, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("repo: list stale provisioning service accounts: %w", err)
	}
	defer rows.Close()
	var out []ServiceAccount
	for rows.Next() {
		var a ServiceAccount
		if err := rows.Scan(&a.ID, &a.ProjectID, &a.Name, &a.HydraClientID, &a.CreatedAt, &a.Labels); err != nil {
			return nil, fmt.Errorf("repo: scan service account: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *ServiceAccountRepository) GetByID(ctx context.Context, id string) (ServiceAccount, error) {
	var a ServiceAccount
	err := r.db.QueryRow(ctx,
		`SELECT `+serviceAccountColumns+` FROM `+serviceAccountFrom+` WHERE sa.id = $1`,
		id,
	).Scan(&a.ID, &a.ProjectID, &a.Name, &a.HydraClientID, &a.CreatedAt, &a.Labels)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServiceAccount{}, ErrNotFound
	}
	if err != nil {
		return ServiceAccount{}, fmt.Errorf("repo: get service account: %w", err)
	}
	return a, nil
}

// GetByHydraClientID looks up the ServiceAccount whose provisioned Hydra
// client_credentials client has the given client_id (design doc 3, "IAM
// AdminのHydra token hookでprincipal_type・principal_idを明示的に注入する"):
// Hydra's `sub` claim defaults to client_id for the Client Credentials
// grant, so the token hook needs this reverse lookup to resolve it back to
// the internal ServiceAccount id.
func (r *ServiceAccountRepository) GetByHydraClientID(ctx context.Context, hydraClientID string) (ServiceAccount, error) {
	var a ServiceAccount
	err := r.db.QueryRow(ctx,
		`SELECT `+serviceAccountColumns+` FROM `+serviceAccountFrom+` WHERE b.hydra_client_id = $1`,
		hydraClientID,
	).Scan(&a.ID, &a.ProjectID, &a.Name, &a.HydraClientID, &a.CreatedAt, &a.Labels)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServiceAccount{}, ErrNotFound
	}
	if err != nil {
		return ServiceAccount{}, fmt.Errorf("repo: get service account by hydra client id: %w", err)
	}
	return a, nil
}

// List returns up to pageSize ServiceAccounts owned by projectID, ordered by
// id, starting after pageToken (the previous page's last id, or "" for the
// first page). The returned nextPageToken is "" once the last page has been
// reached. See UserRepository.List for why ordering is by id rather than
// created_at.
func (r *ServiceAccountRepository) List(ctx context.Context, projectID string, pageSize int, pageToken string) (accounts []ServiceAccount, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+serviceAccountColumns+` FROM `+serviceAccountFrom+`
		 WHERE sa.project_id = $1 AND ($3 = '' OR sa.id > $3::uuid) ORDER BY sa.id LIMIT $2`,
		projectID, pageSize, pageToken,
	)
	if err != nil {
		return nil, "", fmt.Errorf("repo: list service accounts: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var a ServiceAccount
		if err := rows.Scan(&a.ID, &a.ProjectID, &a.Name, &a.HydraClientID, &a.CreatedAt, &a.Labels); err != nil {
			return nil, "", fmt.Errorf("repo: scan service account: %w", err)
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("repo: list service accounts: %w", err)
	}

	if len(accounts) == pageSize && pageSize > 0 {
		nextPageToken = accounts[len(accounts)-1].ID
	}
	return accounts, nextPageToken, nil
}

// Delete removes the account and, in the same statement, the rows that refer to
// it by (type, id) without a foreign key: its role_bindings and its
// group_members rows as a member. A missing id returns ErrNotFound; rows of it
// left behind by an earlier version of this method are removed all the same.
func (r *ServiceAccountRepository) Delete(ctx context.Context, id string) error {
	tag, err := r.db.Exec(ctx,
		`WITH role_bindings_gone AS (
			DELETE FROM role_bindings WHERE principal_type = 'service_account' AND principal_id = $1
		), group_members_gone AS (
			DELETE FROM group_members WHERE member_type = 'service_account' AND member_id = $1
		)
		DELETE FROM service_accounts WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("repo: delete service account: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetHydraClientID persists the Hydra Admin API client_id provisioned for
// id's ServiceAccount as its client_credentials binding (design doc 7),
// replacing a previously set one. It never touches client_secret - that is
// returned to the caller once at creation/rotation time and never stored.
func (r *ServiceAccountRepository) SetHydraClientID(ctx context.Context, id, hydraClientID string) error {
	// The FK to service_accounts turns a missing id into a foreign key
	// violation; check existence first so callers keep getting ErrNotFound.
	tag, err := r.db.Exec(ctx,
		`WITH bound AS (
			INSERT INTO hydra_client_credentials_bindings (service_account_id, hydra_client_id)
			SELECT id, $1::text FROM service_accounts WHERE id = $2
			ON CONFLICT (service_account_id) DO UPDATE SET hydra_client_id = EXCLUDED.hydra_client_id
			RETURNING service_account_id
		)
		UPDATE service_accounts SET provisioning_started_at = NULL
		WHERE id IN (SELECT service_account_id FROM bound)`,
		hydraClientID, id,
	)
	if err != nil {
		return fmt.Errorf("repo: set service account hydra client id: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
