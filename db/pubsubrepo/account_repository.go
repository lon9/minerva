package pubsubrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Account mirrors one row of pubsub_accounts: the NATS Account of a Project.
type Account struct {
	ProjectID        string
	AccountPublicKey string
	SigningKeyRef    string
	// JWTVersion is bumped whenever the Account JWT's content changes, so the
	// convergence loop knows a push is due.
	JWTVersion int64
	// SignedBy is the public key that signed the last Account JWT pushed
	// (empty before the first push). Rotating the operator signing key is done
	// once no ACTIVE Account is signed by the old one (ADR-0107).
	SignedBy string
	State    string
	// FailureReason and FailureCount describe consecutive failed pushes.
	FailureReason string
	FailureCount  int
	NextAttemptAt time.Time
	CreatedAt     time.Time
	// SuspendedAt is set while an operator has force-blocked the Account.
	SuspendedAt   *time.Time
	SuspendReason string
}

// AccountFilter narrows ListAll. Empty fields do not filter.
type AccountFilter struct {
	ProjectID     string
	SuspendedOnly bool
}

// NewAccount is the input of Ensure.
type NewAccount struct {
	ProjectID        string
	AccountPublicKey string
	SigningKeyRef    string
}

// AccountRepository persists the per-Project NATS Account rows.
type AccountRepository struct {
	pool *pgxpool.Pool
}

// NewAccountRepository returns an AccountRepository backed by pool.
func NewAccountRepository(pool *pgxpool.Pool) *AccountRepository {
	return &AccountRepository{pool: pool}
}

const accountColumns = `project_id, account_public_key, signing_key_ref, jwt_version, signed_by, state, failure_reason, failure_count, next_attempt_at, created_at, suspended_at, suspend_reason`

// Ensure inserts the Project's Account if it has none and returns the stored
// row either way. A caller that loses a race adopts the winner's keys, so the
// keys it generated must be discarded when the returned key differs.
func (r *AccountRepository) Ensure(ctx context.Context, n NewAccount) (Account, error) {
	if _, err := r.pool.Exec(ctx,
		`INSERT INTO pubsub_accounts (project_id, account_public_key, signing_key_ref)
		 VALUES ($1, $2, $3) ON CONFLICT (project_id) DO NOTHING`,
		n.ProjectID, n.AccountPublicKey, n.SigningKeyRef); err != nil {
		return Account{}, fmt.Errorf("pubsubrepo: ensure account: %w", err)
	}
	return r.Get(ctx, n.ProjectID)
}

// Get returns the Project's Account, or ErrNotFound.
func (r *AccountRepository) Get(ctx context.Context, projectID string) (Account, error) {
	a, err := scanAccount(r.pool.QueryRow(ctx,
		`SELECT `+accountColumns+` FROM pubsub_accounts WHERE project_id = $1 AND state <> 'DELETED'`, projectID))
	if err != nil {
		return Account{}, notFoundOr(err, "get account")
	}
	return a, nil
}

// BumpJWTVersion marks the Account JWT as changed and returns the new version.
func (r *AccountRepository) BumpJWTVersion(ctx context.Context, projectID string) (int64, error) {
	var v int64
	err := r.pool.QueryRow(ctx,
		`UPDATE pubsub_accounts SET jwt_version = jwt_version + 1, next_attempt_at = now()
		 WHERE project_id = $1 AND state <> 'DELETED' RETURNING jwt_version`, projectID).Scan(&v)
	if err != nil {
		return 0, notFoundOr(err, "bump jwt version")
	}
	return v, nil
}

// Suspend force-blocks the Account and schedules a push of the restricted JWT.
// Suspending a suspended Account keeps the first reason and schedules nothing.
func (r *AccountRepository) Suspend(ctx context.Context, projectID, reason string) (Account, error) {
	return r.setSuspended(ctx, projectID,
		`UPDATE pubsub_accounts SET suspended_at = now(), suspend_reason = $2,
		   jwt_version = jwt_version + 1, next_attempt_at = now()
		 WHERE project_id = $1 AND state IN ('PENDING', 'ACTIVE') AND suspended_at IS NULL
		 RETURNING `+accountColumns, reason)
}

// Resume lifts a suspension and schedules a push of the normal JWT. Resuming
// an Account that is not suspended changes nothing.
func (r *AccountRepository) Resume(ctx context.Context, projectID string) (Account, error) {
	return r.setSuspended(ctx, projectID,
		`UPDATE pubsub_accounts SET suspended_at = NULL, suspend_reason = '',
		   jwt_version = jwt_version + 1, next_attempt_at = now()
		 WHERE project_id = $1 AND state IN ('PENDING', 'ACTIVE') AND suspended_at IS NOT NULL
		 RETURNING `+accountColumns)
}

// setSuspended runs a state-changing UPDATE and falls back to the current row
// when it matched nothing because the change was already in effect.
func (r *AccountRepository) setSuspended(ctx context.Context, projectID, query string, extraArgs ...any) (Account, error) {
	a, err := scanAccount(r.pool.QueryRow(ctx, query, append([]any{projectID}, extraArgs...)...))
	if err == nil {
		return a, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Account{}, fmt.Errorf("pubsubrepo: set account suspension: %w", err)
	}
	return r.Get(ctx, projectID)
}

// ListAll returns live Accounts across Projects ordered by project id, for the
// platform admin service only.
func (r *AccountRepository) ListAll(ctx context.Context, f AccountFilter, pageSize int, pageToken string) (accounts []Account, next string, err error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+accountColumns+` FROM pubsub_accounts
		 WHERE state <> 'DELETED'
		   AND ($1 = '' OR project_id = $1::uuid)
		   AND (NOT $2 OR suspended_at IS NOT NULL)
		   AND ($3 = '' OR project_id > $3::uuid)
		 ORDER BY project_id LIMIT $4`,
		f.ProjectID, f.SuspendedOnly, pageToken, pageSize)
	if err != nil {
		return nil, "", fmt.Errorf("pubsubrepo: list all accounts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, "", fmt.Errorf("pubsubrepo: scan account: %w", err)
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("pubsubrepo: list all accounts: %w", err)
	}
	if pageSize > 0 && len(accounts) == pageSize {
		next = accounts[len(accounts)-1].ProjectID
	}
	return accounts, next, nil
}

// LeaseDue returns up to limit Accounts whose JWT push is due and leases them
// for lease. Accounts are keyed by project_id, so this cannot share leaseDue.
func (r *AccountRepository) LeaseDue(ctx context.Context, limit int, lease time.Duration) ([]Account, error) {
	rows, err := r.pool.Query(ctx,
		`UPDATE pubsub_accounts SET next_attempt_at = now() + make_interval(secs => $2)
		 WHERE project_id IN (
		   SELECT project_id FROM pubsub_accounts
		   WHERE state <> 'DELETED' AND next_attempt_at <= now()
		   ORDER BY next_attempt_at LIMIT $1
		   FOR UPDATE SKIP LOCKED)
		 RETURNING `+accountColumns, limit, lease.Seconds())
	if err != nil {
		return nil, fmt.Errorf("pubsubrepo: lease due accounts: %w", err)
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, fmt.Errorf("pubsubrepo: scan account: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pubsubrepo: lease due accounts: %w", err)
	}
	return out, nil
}

// Converged records that the Account JWT of the given version, signed by
// signedBy, was pushed:
// PENDING becomes ACTIVE and the next verification is scheduled after resync.
// If the JWT changed since version was read (BumpJWTVersion), the Account stays
// due so the newer content is pushed too.
func (r *AccountRepository) Converged(ctx context.Context, projectID string, version int64, signedBy string, resync time.Duration) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE pubsub_accounts SET
		   signed_by = $4,
		   state = CASE WHEN state = 'PENDING' THEN 'ACTIVE' ELSE state END,
		   failure_reason = '', failure_count = 0,
		   next_attempt_at = CASE WHEN jwt_version = $2 THEN now() + make_interval(secs => $3) ELSE now() END
		 WHERE project_id = $1 AND state IN ('PENDING', 'ACTIVE')`,
		projectID, version, resync.Seconds(), signedBy)
	if err != nil {
		return fmt.Errorf("pubsubrepo: converge account: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkDeleting starts the Account's teardown (Project deletion). A DELETING
// Account is no longer pushed by the convergence loop but stays readable by
// Get, so a retried purge can finish it. It is idempotent and returns
// ErrNotFound for an unknown or DELETED Account.
func (r *AccountRepository) MarkDeleting(ctx context.Context, projectID string) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE pubsub_accounts SET state = 'DELETING'
		 WHERE project_id = $1 AND state IN ('PENDING', 'ACTIVE')`, projectID)
	if err != nil {
		return fmt.Errorf("pubsubrepo: mark account deleting: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	_, err = r.Get(ctx, projectID)
	return err
}

// MarkDeleted ends the teardown of a DELETING Account; Get no longer returns
// it. It returns ErrNotFound unless the Account is DELETING.
func (r *AccountRepository) MarkDeleted(ctx context.Context, projectID string) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE pubsub_accounts SET state = 'DELETED'
		 WHERE project_id = $1 AND state = 'DELETING'`, projectID)
	if err != nil {
		return fmt.Errorf("pubsubrepo: mark account deleted: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RecordFailure stores why the Account JWT could not be pushed and backs off.
func (r *AccountRepository) RecordFailure(ctx context.Context, projectID, reason string) error {
	return recordFailure(ctx, r.pool, "pubsub_accounts", "project_id", projectID, reason)
}

func scanAccount(row pgx.Row) (Account, error) {
	var a Account
	err := row.Scan(&a.ProjectID, &a.AccountPublicKey, &a.SigningKeyRef, &a.JWTVersion, &a.SignedBy, &a.State, &a.FailureReason, &a.FailureCount, &a.NextAttemptAt, &a.CreatedAt, &a.SuspendedAt, &a.SuspendReason)
	return a, err
}

// CountByState returns the non-DELETED Accounts per state, for the state gauge.
func (r *AccountRepository) CountByState(ctx context.Context) (map[string]int, error) {
	return countByState(ctx, r.pool, "pubsub_accounts")
}

// CountNotSignedBy counts the ACTIVE Accounts whose JWT in the cluster was not
// signed by signedBy: the ones that still depend on an older operator signing
// key (ADR-0107).
func (r *AccountRepository) CountNotSignedBy(ctx context.Context, signedBy string) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM pubsub_accounts WHERE state = 'ACTIVE' AND signed_by <> $1`, signedBy).Scan(&n); err != nil {
		return 0, fmt.Errorf("pubsubrepo: count accounts not signed by key: %w", err)
	}
	return n, nil
}
