package projectrepo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// QuotaKindApplication is the quota kind of Application CRDs (ADR-0097). One
// reserved unit is one Application.
const QuotaKindApplication = "application"

// QuotaKindFunction is the quota kind of Function CRDs. One reserved unit is one
// Function, and it weighs the same as one Application against the cluster's
// capacity_units: a Function costs about as much etcd (docs/design/function-design.md 5章,
// measured in spike S4). The Knative controllers' memory and the Traefik routes
// scale with Function count too, so Functions also have lines of their own
// (clusters.function_placement and function_capacity, ADR-0146).
const QuotaKindFunction = "function"

// QuotaKindDatabase is the quota kind of Database CRDs. One reserved unit is
// one Database, whatever its plan or HA setting: the Pods and volumes a
// Database adds are a capacity-planning question that is still open
// (docs/design/database-service-design.md 9章), so the weight is a flat one until it is
// measured. The per-Project limits on count, total storage and HA are enforced
// by database-admin itself, not here.
const QuotaKindDatabase = "database"

// QuotaKindKV is the quota kind of KVStore CRDs. Units are weighted by the plan's maxmemory
// (kv.nano is one unit, kv.small four, kv.medium sixteen; services/kv QuotaUnits). The weights
// are provisional until the capacity measurement (docs/todo/kv-service-implementation-todo.md,
// Phase 5). The per-Project limits are enforced by kv-admin itself, not here.
const QuotaKindKV = "kv"

// QuotaKindVolume is the quota kind of Volume CRDs (ADR-0176). One reserved unit is one Volume,
// whatever its size, until the storage capacity of a workload cluster is measured; the Volume's
// GiB are limited per Environment by application-admin, and the count per Project there too.
const QuotaKindVolume = "volume"

var (
	// ErrClusterFull is returned by Reserve when the Project's cluster has no
	// unreserved capacity left for the request.
	ErrClusterFull = errors.New("projectrepo: workload cluster has no capacity for this reservation")
	// ErrUnknownQuotaKind is returned for a kind that has no quota.
	ErrUnknownQuotaKind = errors.New("projectrepo: unknown quota kind")
)

var knownQuotaKinds = map[string]bool{QuotaKindApplication: true, QuotaKindFunction: true, QuotaKindDatabase: true, QuotaKindKV: true, QuotaKindVolume: true}

// QuotaRepository keeps what each Project has reserved on its cluster
// (project_quotas, ADR-0097 "クォータと容量").
type QuotaRepository struct {
	db querier
}

func NewQuotaRepository(db querier) *QuotaRepository {
	return &QuotaRepository{db: db}
}

// Reserved returns how many units of kind the Project has reserved (0 when
// it never reserved any).
func (r *QuotaRepository) Reserved(ctx context.Context, projectID, kind string) (int, error) {
	var reserved int
	err := r.db.QueryRow(ctx,
		`SELECT reserved FROM project_quotas WHERE project_id = $1 AND kind = $2`, projectID, kind).Scan(&reserved)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("projectrepo: get reserved quota: %w", err)
	}
	return reserved, nil
}

// Reserve adds delta units of kind to the Project's reservation and returns
// the new total. A positive delta is refused with ErrClusterFull when the
// cluster's live Projects would then reserve more than its capacity_units (or,
// for Functions, more Functions than its function_capacity),
// and with ErrInvalidState once the Project is no longer ACTIVE. A negative
// delta hands units back (never below zero) and is allowed in any state, so
// the deletion cascade can return what it frees. ErrNotFound for an unknown
// Project.
//
// The capacity check and the write are one statement without a lock:
// concurrent reservations can overshoot the cap slightly, the same soft-target
// stance as fill-first placement. The overshoot is bounded by how many ran at
// once (a 40-way race on a cap of 10 granted 12), and once the cap is passed
// every later reservation is refused; the cap guards cluster capacity, not a
// per-tenant entitlement, so it is not serialised (INV-07).
func (r *QuotaRepository) Reserve(ctx context.Context, projectID, kind string, delta int) (int, error) {
	if !knownQuotaKinds[kind] {
		return 0, fmt.Errorf("%w: %q", ErrUnknownQuotaKind, kind)
	}
	var state ProjectState
	var clusterID string
	err := r.db.QueryRow(ctx, `SELECT state, cluster_id FROM projects WHERE id = $1`, projectID).Scan(&state, &clusterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("projectrepo: reserve quota: %w", err)
	}
	if delta < 0 {
		return r.giveBack(ctx, projectID, kind, delta)
	}
	if state != StateActive {
		return 0, ErrInvalidState
	}

	var reserved int
	err = r.db.QueryRow(ctx,
		`INSERT INTO project_quotas (project_id, kind, reserved)
		 SELECT $1::uuid, $2::text, $3::int
		 FROM clusters c
		 CROSS JOIN LATERAL (
		   SELECT COALESCE(SUM(q.reserved), 0) AS units,
		     COALESCE(SUM(q.reserved) FILTER (WHERE q.kind = 'function'), 0) AS functions
		   FROM project_quotas q
		   JOIN projects p ON p.id = q.project_id
		   WHERE p.cluster_id = c.id AND p.state <> 'DELETED') used
		 WHERE c.id = $4::text
		   AND used.units + $3::int <= c.capacity_units
		   AND ($2::text <> 'function' OR used.functions + $3::int <= c.function_capacity)
		 ON CONFLICT (project_id, kind) DO UPDATE SET reserved = project_quotas.reserved + EXCLUDED.reserved
		 RETURNING reserved`,
		projectID, kind, delta, clusterID).Scan(&reserved)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrClusterFull
	}
	if err != nil {
		return 0, fmt.Errorf("projectrepo: reserve quota: %w", err)
	}
	return reserved, nil
}

func (r *QuotaRepository) giveBack(ctx context.Context, projectID, kind string, delta int) (int, error) {
	var reserved int
	err := r.db.QueryRow(ctx,
		`INSERT INTO project_quotas (project_id, kind, reserved) VALUES ($1::uuid, $2::text, 0)
		 ON CONFLICT (project_id, kind) DO UPDATE SET reserved = GREATEST(project_quotas.reserved + $3::int, 0)
		 RETURNING reserved`,
		projectID, kind, delta).Scan(&reserved)
	if err != nil {
		return 0, fmt.Errorf("projectrepo: return quota: %w", err)
	}
	return reserved, nil
}

// ReconcileResult is what one Reconcile pass found for a kind.
type ReconcileResult struct {
	// Drifted is how many Projects' reservations differed from the real count.
	Drifted int
	// Corrected is how many of those were overwritten this pass, because the
	// same real count had been seen on the previous pass too.
	Corrected int
}

// Reconcile compares a kind's reservations with the real resource counts the
// owning service observed (actual: project ID -> count; a Project absent from
// it has none). A reservation that differs is only remembered the first time;
// when the next pass sees the same count, reserved is overwritten with it. The
// confirmation keeps a reservation made while the service was counting from
// being treated as a leak, and the overwrite is guarded on the reserved value
// that was read, so a Reserve in between wins. Counts for Projects Project
// Service does not know are ignored; a counted Project with no row gets one
// (reserved 0) so the same confirmation applies.
func (r *QuotaRepository) Reconcile(ctx context.Context, kind string, actual map[string]int) (ReconcileResult, error) {
	var res ReconcileResult
	if !knownQuotaKinds[kind] {
		return res, fmt.Errorf("%w: %q", ErrUnknownQuotaKind, kind)
	}
	rows, err := r.db.Query(ctx,
		`SELECT q.project_id::text, q.reserved, q.drift_observed
		 FROM project_quotas q JOIN projects p ON p.id = q.project_id
		 WHERE q.kind = $1 AND p.state <> 'DELETED'`, kind)
	if err != nil {
		return res, fmt.Errorf("projectrepo: list quotas to reconcile: %w", err)
	}
	type row struct {
		projectID string
		reserved  int
		observed  *int
	}
	var existing []row
	seen := make(map[string]bool)
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.projectID, &x.reserved, &x.observed); err != nil {
			rows.Close()
			return res, fmt.Errorf("projectrepo: scan quota: %w", err)
		}
		existing = append(existing, x)
		seen[x.projectID] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return res, fmt.Errorf("projectrepo: list quotas to reconcile: %w", err)
	}

	for _, x := range existing {
		want := actual[x.projectID]
		switch {
		case x.reserved == want:
			if x.observed != nil {
				if _, err := r.db.Exec(ctx, `UPDATE project_quotas SET drift_observed = NULL WHERE project_id = $1 AND kind = $2`, x.projectID, kind); err != nil {
					return res, fmt.Errorf("projectrepo: clear quota drift: %w", err)
				}
			}
		case x.observed != nil && *x.observed == want:
			tag, err := r.db.Exec(ctx,
				`UPDATE project_quotas SET reserved = $3, drift_observed = NULL
				 WHERE project_id = $1 AND kind = $2 AND reserved = $4`, x.projectID, kind, want, x.reserved)
			if err != nil {
				return res, fmt.Errorf("projectrepo: correct quota: %w", err)
			}
			res.Drifted++
			if tag.RowsAffected() > 0 {
				res.Corrected++
			}
		default:
			if _, err := r.db.Exec(ctx, `UPDATE project_quotas SET drift_observed = $3 WHERE project_id = $1 AND kind = $2`, x.projectID, kind, want); err != nil {
				return res, fmt.Errorf("projectrepo: record quota drift: %w", err)
			}
			res.Drifted++
		}
	}
	for projectID, n := range actual {
		if seen[projectID] || n <= 0 {
			continue
		}
		tag, err := r.db.Exec(ctx,
			`INSERT INTO project_quotas (project_id, kind, reserved, drift_observed)
			 SELECT id, $2::text, 0, $3::int FROM projects WHERE id::text = $1 AND state <> 'DELETED'
			 ON CONFLICT DO NOTHING`, projectID, kind, n)
		if err != nil {
			return res, fmt.Errorf("projectrepo: record unreserved resources: %w", err)
		}
		if tag.RowsAffected() > 0 {
			res.Drifted++
		}
	}
	return res, nil
}
