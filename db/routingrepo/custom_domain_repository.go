package routingrepo

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
)

const (
	stateProvisioning = "PROVISIONING"
	statePendingDNS   = "PENDING_DNS"
	stateReleased     = "RELEASED"

	// Kinds of workload a custom domain can point at; they match the CRD's
	// targetRef kinds (ADR-0112).
	TargetKindApplication = "Application"
	TargetKindFunction    = "Function"

	// uniqueViolation is the SQLSTATE of a unique_violation.
	uniqueViolation = "23505"

	// holdingStatesSQL must stay in sync with the partial unique index in
	// db/routing/migrations/000001 and services/routing.State.HoldsHostname.
	holdingStatesSQL = `('PROVISIONING','ACTIVE','DNS_MISCONFIGURED','FAILED','DELETING')`

	// liveStatesSQL are the states that count against the per-project and
	// per-target domain limits: everything that has not ended.
	liveStatesSQL = `('PENDING_DNS','PROVISIONING','ACTIVE','DNS_MISCONFIGURED','FAILED','DELETING')`

	// leasableStatesSQL are the states a verification worker re-checks.
	leasableStatesSQL = `('PENDING_DNS','ACTIVE','DNS_MISCONFIGURED')`

	customDomainColumns = `id, project_id, environment_id, target_kind, target_id, cluster_id, hostname,
		verification_token, state, last_check, next_check_at, failure_reason,
		created_at, verified_at, deleted_at, labels, task_id`
)

// CustomDomain mirrors one row of the custom_domains table
// (routing-service-design.md 3.1). State holds the services/routing.State
// string values.
type CustomDomain struct {
	ID                string
	ProjectID         string
	EnvironmentID     string
	TargetKind        string
	TargetID          string
	ClusterID         string
	Hostname          string
	VerificationToken string
	State             string
	// LastCheck is the JSON of the last DNS check, nil before the first one.
	LastCheck     []byte
	NextCheckAt   time.Time
	FailureReason string
	CreatedAt     time.Time
	VerifiedAt    *time.Time
	DeletedAt     *time.Time
	// Labels holds the reserved paas.dev/managed-by label (ADR-0130 decision 16);
	// never nil after a read.
	Labels map[string]string
	// TaskID is the Task that owns the claim (ADR-0157), "" if none.
	TaskID string
}

// NewCustomDomain is the input of Create.
type NewCustomDomain struct {
	ProjectID         string
	EnvironmentID     string
	TargetKind        string
	TargetID          string
	ClusterID         string
	Hostname          string
	VerificationToken string
	Labels            map[string]string
	TaskID            string
}

// ListFilter narrows List and CountLive. ProjectID is required; the other
// fields apply when non-empty.
type ListFilter struct {
	ProjectID     string
	EnvironmentID string
	// TargetKind and TargetID narrow to one Application or Function; TargetID
	// only filters together with TargetKind.
	TargetKind string
	TargetID   string
	// Hostname narrows to the one domain holding it; it must already be
	// normalized.
	Hostname string
}

// AllFilter narrows ListAll, across projects. Empty fields do not filter. An
// empty State lists the live states only; a set State lists exactly that state,
// so ended domains (RELEASED, EXPIRED) can be inspected.
type AllFilter struct {
	Hostname  string
	ProjectID string
	State     string
}

// CustomDomainRepository is the custom_domains repository. It holds a pool
// (not a bare querier) because Provision needs its own transaction.
type CustomDomainRepository struct {
	pool *pgxpool.Pool
}

func NewCustomDomainRepository(pool *pgxpool.Pool) *CustomDomainRepository {
	return &CustomDomainRepository{pool: pool}
}

// Create inserts a PENDING_DNS claim that is due for its first check at once.
func (r *CustomDomainRepository) Create(ctx context.Context, n NewCustomDomain) (CustomDomain, error) {
	row := r.pool.QueryRow(ctx,
		`INSERT INTO custom_domains
		   (project_id, environment_id, target_kind, target_id, cluster_id, hostname, verification_token, state, labels, task_id)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, 'PENDING_DNS', $8, $9)
		 RETURNING `+customDomainColumns,
		n.ProjectID, n.EnvironmentID, n.TargetKind, n.TargetID, n.ClusterID, n.Hostname, n.VerificationToken,
		managedlabel.OrEmpty(n.Labels), n.TaskID)
	d, err := scanCustomDomain(row)
	if err != nil {
		return CustomDomain{}, fmt.Errorf("routingrepo: create custom domain: %w", err)
	}
	return d, nil
}

// UpdateLabels replaces the label set of the domain id of projectID and returns
// it. It changes nothing else, so it does not disturb the verification loop. A
// domain of another project, and one that is being deleted or has ended, is
// indistinguishable from a missing one (ErrNotFound). The write happens only
// while the labels are still expected (etag.ErrMismatch otherwise), so the etag
// check of the caller and this write are one atomic step.
func (r *CustomDomainRepository) UpdateLabels(ctx context.Context, projectID, id string, labels, expected map[string]string) (CustomDomain, error) {
	d, err := scanCustomDomain(r.pool.QueryRow(ctx,
		`UPDATE custom_domains SET labels = $3
		 WHERE id = $1 AND project_id = $2 AND labels = $4 AND state NOT IN ('DELETING','RELEASED','EXPIRED')
		 RETURNING `+customDomainColumns,
		id, projectID, managedlabel.OrEmpty(labels), managedlabel.OrEmpty(expected)))
	if errors.Is(err, pgx.ErrNoRows) {
		current, getErr := r.Get(ctx, projectID, id)
		if getErr == nil && !maps.Equal(current.Labels, expected) {
			return CustomDomain{}, etag.ErrMismatch
		}
	}
	return d, notFoundOr(err, "update custom domain labels")
}

// Get returns the domain id if it belongs to projectID, so a domain of another
// project is indistinguishable from a missing one.
func (r *CustomDomainRepository) Get(ctx context.Context, projectID, id string) (CustomDomain, error) {
	d, err := scanCustomDomain(r.pool.QueryRow(ctx,
		`SELECT `+customDomainColumns+` FROM custom_domains WHERE id = $1 AND project_id = $2`,
		id, projectID))
	return d, notFoundOr(err, "get custom domain")
}

// GetByID returns the domain regardless of project. For internal workers and
// the platform admin service only; tenant paths use Get.
func (r *CustomDomainRepository) GetByID(ctx context.Context, id string) (CustomDomain, error) {
	d, err := scanCustomDomain(r.pool.QueryRow(ctx,
		`SELECT `+customDomainColumns+` FROM custom_domains WHERE id = $1`, id))
	return d, notFoundOr(err, "get custom domain")
}

// FindHolder returns the domain currently holding hostname (a state in the
// partial unique index), or ErrNotFound.
func (r *CustomDomainRepository) FindHolder(ctx context.Context, hostname string) (CustomDomain, error) {
	d, err := scanCustomDomain(r.pool.QueryRow(ctx,
		`SELECT `+customDomainColumns+` FROM custom_domains
		 WHERE hostname = $1 AND state IN `+holdingStatesSQL, hostname))
	return d, notFoundOr(err, "find holder")
}

// List returns up to pageSize live domains matching f ordered by id, after
// pageToken (the previous page's last id). Released and expired domains are
// not listed. nextPageToken is empty on the last page.
func (r *CustomDomainRepository) List(ctx context.Context, f ListFilter, pageSize int, pageToken string) (domains []CustomDomain, nextPageToken string, err error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+customDomainColumns+` FROM custom_domains
		 WHERE project_id = $1
		   AND ($2 = '' OR environment_id = $2::uuid)
		   AND ($3 = '' OR target_kind = $3)
		   AND ($4 = '' OR target_id = $4)
		   AND ($5 = '' OR hostname = $5)
		   AND ($6 = '' OR id > $6::uuid)
		   AND state IN `+liveStatesSQL+`
		 ORDER BY id LIMIT $7`,
		f.ProjectID, f.EnvironmentID, f.TargetKind, f.TargetID, f.Hostname, pageToken, pageSize)
	if err != nil {
		return nil, "", fmt.Errorf("routingrepo: list custom domains: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		d, err := scanCustomDomain(rows)
		if err != nil {
			return nil, "", fmt.Errorf("routingrepo: scan custom domain: %w", err)
		}
		domains = append(domains, d)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("routingrepo: list custom domains: %w", err)
	}
	if pageSize > 0 && len(domains) == pageSize {
		nextPageToken = domains[len(domains)-1].ID
	}
	return domains, nextPageToken, nil
}

// ListAll is List across projects, for the platform admin service only.
func (r *CustomDomainRepository) ListAll(ctx context.Context, f AllFilter, pageSize int, pageToken string) (domains []CustomDomain, nextPageToken string, err error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+customDomainColumns+` FROM custom_domains
		 WHERE ($1 = '' OR hostname = $1)
		   AND ($2 = '' OR project_id = $2::uuid)
		   AND (($3 = '' AND state IN `+liveStatesSQL+`) OR state = $3)
		   AND ($4 = '' OR id > $4::uuid)
		 ORDER BY id LIMIT $5`,
		f.Hostname, f.ProjectID, f.State, pageToken, pageSize)
	if err != nil {
		return nil, "", fmt.Errorf("routingrepo: list all custom domains: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		d, err := scanCustomDomain(rows)
		if err != nil {
			return nil, "", fmt.Errorf("routingrepo: scan custom domain: %w", err)
		}
		domains = append(domains, d)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("routingrepo: list all custom domains: %w", err)
	}
	if pageSize > 0 && len(domains) == pageSize {
		nextPageToken = domains[len(domains)-1].ID
	}
	return domains, nextPageToken, nil
}

// CountLive counts the domains matching f that have not ended (for the
// per-project and per-target limits).
func (r *CustomDomainRepository) CountLive(ctx context.Context, f ListFilter) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM custom_domains
		 WHERE project_id = $1
		   AND ($2 = '' OR environment_id = $2::uuid)
		   AND ($3 = '' OR target_kind = $3)
		   AND ($4 = '' OR target_id = $4)
		   AND state IN `+liveStatesSQL,
		f.ProjectID, f.EnvironmentID, f.TargetKind, f.TargetID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("routingrepo: count custom domains: %w", err)
	}
	return n, nil
}

// LeaseDue returns up to limit domains whose next_check_at has passed and
// pushes their next_check_at forward by lease, so concurrent workers (and
// replicas) never receive the same row. A worker that dies simply lets the
// lease run out and the row is picked up again.
func (r *CustomDomainRepository) LeaseDue(ctx context.Context, limit int, lease time.Duration) ([]CustomDomain, error) {
	rows, err := r.pool.Query(ctx,
		`UPDATE custom_domains SET next_check_at = now() + make_interval(secs => $2)
		 WHERE id IN (
		   SELECT id FROM custom_domains
		   WHERE state IN `+leasableStatesSQL+` AND next_check_at <= now()
		   ORDER BY next_check_at LIMIT $1
		   FOR UPDATE SKIP LOCKED)
		 RETURNING `+customDomainColumns,
		limit, lease.Seconds())
	if err != nil {
		return nil, fmt.Errorf("routingrepo: lease due custom domains: %w", err)
	}
	defer rows.Close()

	var out []CustomDomain
	for rows.Next() {
		d, err := scanCustomDomain(rows)
		if err != nil {
			return nil, fmt.Errorf("routingrepo: scan custom domain: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("routingrepo: lease due custom domains: %w", err)
	}
	return out, nil
}

// RecordCheck stores the outcome of a DNS check: the resulting state, the
// check's JSON and when to check next.
func (r *CustomDomainRepository) RecordCheck(ctx context.Context, id, state string, lastCheck []byte, nextCheckAt time.Time) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE custom_domains SET state = $2, last_check = $3, next_check_at = $4 WHERE id = $1`,
		id, state, lastCheck, nextCheckAt)
	if err != nil {
		return fmt.Errorf("routingrepo: record check: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetState moves a domain to state with an explanatory reason. deletedAt, when
// non-nil, records when the domain was deleted/released.
func (r *CustomDomainRepository) SetState(ctx context.Context, id, state, reason string, deletedAt *time.Time) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE custom_domains SET state = $2, failure_reason = $3, deleted_at = COALESCE($4, deleted_at)
		 WHERE id = $1`,
		id, state, reason, deletedAt)
	if err != nil {
		return fmt.Errorf("routingrepo: set state: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// TransitionState is SetState guarded by the state the caller observed: it
// changes nothing and returns false when the domain is no longer in from, so a
// worker acting on a stale read cannot undo a concurrent delete or takeover.
func (r *CustomDomainRepository) TransitionState(ctx context.Context, id, from, to, reason string, deletedAt *time.Time) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE custom_domains SET state = $3, failure_reason = $4, deleted_at = COALESCE($5, deleted_at)
		 WHERE id = $1 AND state = $2`,
		id, from, to, reason, deletedAt)
	if err != nil {
		return false, fmt.Errorf("routingrepo: transition state: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// MarkExpiryNotified records that the owner was told the certificate expiring at
// notAfter is about to lapse. It reports true only for the call that recorded it,
// so replicas racing on the same domain announce it once; a renewed certificate
// has a new notAfter and is announced again. Domains that are not ACTIVE are left alone.
func (r *CustomDomainRepository) MarkExpiryNotified(ctx context.Context, id string, notAfter time.Time) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE custom_domains SET expiry_notified_for = $2
		 WHERE id = $1 AND state = 'ACTIVE' AND expiry_notified_for IS DISTINCT FROM $2`,
		id, notAfter)
	if err != nil {
		return false, fmt.Errorf("routingrepo: mark expiry notified: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// Provision moves the PENDING_DNS domain id to PROVISIONING in one transaction,
// resolving a competing holder of the same hostname (ADR-0104 4.).
//
// observedHolderID is the holder the caller looked at when it checked the
// holder's TXT record ("" if there was none), and holderKeepsClaim is that
// check's outcome. If the actual holder differs, ErrHolderChanged is returned
// and nothing is modified. If the holder still proves ownership the claim is
// refused with ErrHostnameHeld; otherwise the holder is RELEASED and returned
// so the caller can delete its CRD and audit the takeover.
func (r *CustomDomainRepository) Provision(ctx context.Context, id, observedHolderID string, holderKeepsClaim bool) (released *CustomDomain, err error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("routingrepo: begin provision: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	target, err := scanCustomDomain(tx.QueryRow(ctx,
		`SELECT `+customDomainColumns+` FROM custom_domains WHERE id = $1 FOR UPDATE`, id))
	if err := notFoundOr(err, "lock custom domain"); err != nil {
		return nil, err
	}
	if target.State != statePendingDNS {
		return nil, fmt.Errorf("%w: %s cannot be provisioned from %s", ErrInvalidState, id, target.State)
	}

	holder, err := scanCustomDomain(tx.QueryRow(ctx,
		`SELECT `+customDomainColumns+` FROM custom_domains
		 WHERE hostname = $1 AND state IN `+holdingStatesSQL+` AND id <> $2 FOR UPDATE`,
		target.Hostname, id))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// No holder now. If the caller observed one it was released meanwhile,
		// which leaves the hostname free, so proceed.
	case err != nil:
		return nil, fmt.Errorf("routingrepo: lock holder: %w", err)
	default:
		if holder.ID != observedHolderID {
			return nil, ErrHolderChanged
		}
		if holderKeepsClaim {
			return nil, ErrHostnameHeld
		}
		if _, err := tx.Exec(ctx,
			`UPDATE custom_domains SET state = $2, deleted_at = now() WHERE id = $1`,
			holder.ID, stateReleased); err != nil {
			return nil, fmt.Errorf("routingrepo: release holder: %w", err)
		}
		holder.State = stateReleased
		released = &holder
	}

	if _, err := tx.Exec(ctx,
		`UPDATE custom_domains SET state = $2, verified_at = now(), failure_reason = '' WHERE id = $1`,
		id, stateProvisioning); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
			return nil, ErrHolderChanged
		}
		return nil, fmt.Errorf("routingrepo: provision: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("routingrepo: commit provision: %w", err)
	}
	return released, nil
}

func scanCustomDomain(row pgx.Row) (CustomDomain, error) {
	var d CustomDomain
	err := row.Scan(&d.ID, &d.ProjectID, &d.EnvironmentID, &d.TargetKind, &d.TargetID, &d.ClusterID, &d.Hostname,
		&d.VerificationToken, &d.State, &d.LastCheck, &d.NextCheckAt, &d.FailureReason,
		&d.CreatedAt, &d.VerifiedAt, &d.DeletedAt, &d.Labels, &d.TaskID)
	return d, err
}

func notFoundOr(err error, what string) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	default:
		return fmt.Errorf("routingrepo: %s: %w", what, err)
	}
}

// CountByState counts every domain row per state, ended ones (RELEASED,
// EXPIRED) included. States with no rows are absent from the map.
func (r *CustomDomainRepository) CountByState(ctx context.Context) (map[string]int, error) {
	rows, err := r.pool.Query(ctx, `SELECT state, count(*) FROM custom_domains GROUP BY state`)
	if err != nil {
		return nil, fmt.Errorf("routingrepo: count custom domains by state: %w", err)
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			return nil, fmt.Errorf("routingrepo: scan state count: %w", err)
		}
		counts[state] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("routingrepo: count custom domains by state: %w", err)
	}
	return counts, nil
}
