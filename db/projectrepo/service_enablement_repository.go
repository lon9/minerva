package projectrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ServiceEnablement mirrors one row of the project_service_enablements table
// (ADR-0030).
type ServiceEnablement struct {
	ProjectID   string
	ServiceName string
	EnabledAt   time.Time
	EnabledBy   string
	// PropagatedAt is when IAM was seen to have applied the enablement; nil
	// while it has not.
	PropagatedAt *time.Time
}

type ServiceEnablementRepository struct {
	db querier
}

func NewServiceEnablementRepository(db querier) *ServiceEnablementRepository {
	return &ServiceEnablementRepository{db: db}
}

// Create inserts an enablement row. The (project_id, service_name) primary
// key makes enabling an already-enabled service fail here - callers (the
// EnableService RPC) are expected to check ListByProject/Get first if they
// want idempotent-enable semantics; ADR-0030 does not require it.
//
// The project's services_version is bumped by the same statement (ADR-0100
// Decision 2), and the service is added to its history (ADR-0076 Decision 5),
// so a failed insert leaves both untouched. An unknown project yields
// ErrNotFound.
func (r *ServiceEnablementRepository) Create(ctx context.Context, projectID, serviceName, enabledBy string) (ServiceEnablement, error) {
	var e ServiceEnablement
	err := r.db.QueryRow(ctx,
		`WITH bumped AS (
		   UPDATE projects SET services_version = services_version + 1 WHERE id = $1 RETURNING id, services_version
		 ), recorded AS (
		   INSERT INTO project_service_history (project_id, service_name) SELECT id, $2 FROM bumped
		   ON CONFLICT DO NOTHING
		 )
		 INSERT INTO project_service_enablements (project_id, service_name, enabled_by, services_version)
		 SELECT id, $2, $3, services_version FROM bumped
		 RETURNING project_id, service_name, enabled_at, enabled_by`,
		projectID, serviceName, enabledBy,
	).Scan(&e.ProjectID, &e.ServiceName, &e.EnabledAt, &e.EnabledBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServiceEnablement{}, fmt.Errorf("projectrepo: create service enablement: %w", ErrNotFound)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
		return ServiceEnablement{}, fmt.Errorf("projectrepo: create service enablement %q: %w", serviceName, ErrAlreadyEnabled)
	}
	if err != nil {
		return ServiceEnablement{}, fmt.Errorf("projectrepo: create service enablement: %w", err)
	}
	return e, nil
}

// Delete removes the enablement row for (projectID, serviceName) - used both
// by DisableService and by EnableService's compensating rollback when
// notifying the target service fails.
//
// The project's services_version is bumped by the same statement, and only
// when a row was actually deleted (ADR-0100 Decision 2).
func (r *ServiceEnablementRepository) Delete(ctx context.Context, projectID, serviceName string) error {
	tag, err := r.db.Exec(ctx,
		`WITH deleted AS (
		   DELETE FROM project_service_enablements WHERE project_id = $1 AND service_name = $2 RETURNING project_id
		 )
		 UPDATE projects SET services_version = services_version + 1 WHERE id IN (SELECT project_id FROM deleted)`,
		projectID, serviceName)
	if err != nil {
		return fmt.Errorf("projectrepo: delete service enablement: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListByProject returns every enabled service for projectID, ordered by
// service_name. Like environments, a project's enabled-service count is
// expected to stay small, so there is no pagination concern.
func (r *ServiceEnablementRepository) ListByProject(ctx context.Context, projectID string) ([]ServiceEnablement, error) {
	rows, err := r.db.Query(ctx,
		`SELECT project_id, service_name, enabled_at, enabled_by, propagated_at FROM project_service_enablements WHERE project_id = $1 ORDER BY service_name`,
		projectID,
	)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: list service enablements: %w", err)
	}
	defer rows.Close()

	var result []ServiceEnablement
	for rows.Next() {
		var e ServiceEnablement
		if err := rows.Scan(&e.ProjectID, &e.ServiceName, &e.EnabledAt, &e.EnabledBy, &e.PropagatedAt); err != nil {
			return nil, fmt.Errorf("projectrepo: scan service enablement: %w", err)
		}
		result = append(result, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("projectrepo: list service enablements: %w", err)
	}
	return result, nil
}

// ListEverEnabled returns the name of every service the Project has enabled at
// any time, ordered by name. Cleanup uses it instead of ListByProject: a
// disabled service keeps the data it stored (ADR-0076 Decision 5).
func (r *ServiceEnablementRepository) ListEverEnabled(ctx context.Context, projectID string) ([]string, error) {
	rows, err := r.db.Query(ctx,
		`SELECT service_name FROM project_service_history WHERE project_id = $1 ORDER BY service_name`, projectID)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: list service history: %w", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("projectrepo: list service history: %w", err)
	}
	return names, nil
}

// ServicesSnapshot is one Project's whole set of enabled services together with
// its services_version, read in one statement so the two always agree (ADR-0100
// Decision 2).
type ServicesSnapshot struct {
	ProjectID string
	Services  []string
	Version   int64
}

// ListUnpublishedServices returns up to limit Projects whose enabled services
// changed since they were last published (services_version >
// services_published_version), oldest change first. A Project whose last
// service was just disabled is returned with an empty Services: IAM has to
// hear that nothing is enabled any more. A Project that never changed has
// nothing to publish - consumers treat an unknown Project as having enabled no
// OPT_IN service.
func (r *ServiceEnablementRepository) ListUnpublishedServices(ctx context.Context, limit int) ([]ServicesSnapshot, error) {
	return r.listSnapshots(ctx, "list unpublished services",
		`SELECT p.id, p.services_version, COALESCE(array_agg(e.service_name ORDER BY e.service_name) FILTER (WHERE e.service_name IS NOT NULL), '{}')
		 FROM projects p LEFT JOIN project_service_enablements e ON e.project_id = p.id
		 WHERE p.services_version > p.services_published_version
		 GROUP BY p.id ORDER BY p.updated_at, p.id LIMIT $1`, limit)
}

// ListServicesChanged returns every Project whose enabled services ever
// changed (services_version > 0) or that has an enabled service, the input of
// the periodic reconciliation republish (ADR-0100 Decision 2): a message lost
// inside the broker heals without waiting for the next change. A Project whose
// last service was disabled is returned with an empty Services: if that message
// is lost, IAM would keep treating the service as enabled.
func (r *ServiceEnablementRepository) ListServicesChanged(ctx context.Context) ([]ServicesSnapshot, error) {
	return r.listSnapshots(ctx, "list projects with changed services",
		`SELECT p.id, p.services_version, COALESCE(array_agg(e.service_name ORDER BY e.service_name) FILTER (WHERE e.service_name IS NOT NULL), '{}')
		 FROM projects p LEFT JOIN project_service_enablements e ON e.project_id = p.id
		 GROUP BY p.id HAVING p.services_version > 0 OR count(e.service_name) > 0 ORDER BY p.id`)
}

// MarkServicesPublished records that version of the Project's enabled services
// reached the event bus. It never moves backwards, so a late acknowledgement of
// an older version cannot re-queue the Project; a newer services_version stays
// listed.
func (r *ServiceEnablementRepository) MarkServicesPublished(ctx context.Context, projectID string, version int64) error {
	_, err := r.db.Exec(ctx,
		`UPDATE projects SET services_published_version = $2 WHERE id = $1 AND services_published_version < $2`, projectID, version)
	if err != nil {
		return fmt.Errorf("projectrepo: mark services published: %w", err)
	}
	return nil
}

func (r *ServiceEnablementRepository) listSnapshots(ctx context.Context, what, query string, args ...any) ([]ServicesSnapshot, error) {
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: %s: %w", what, err)
	}
	defer rows.Close()

	var out []ServicesSnapshot
	for rows.Next() {
		var s ServicesSnapshot
		if err := rows.Scan(&s.ProjectID, &s.Version, &s.Services); err != nil {
			return nil, fmt.Errorf("projectrepo: %s: scan: %w", what, err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("projectrepo: %s: %w", what, err)
	}
	return out, nil
}

// Get resolves a single enablement row, used by EnableService to check
// "already enabled" before calling out to the target service.
func (r *ServiceEnablementRepository) Get(ctx context.Context, projectID, serviceName string) (ServiceEnablement, error) {
	var e ServiceEnablement
	err := r.db.QueryRow(ctx,
		`SELECT project_id, service_name, enabled_at, enabled_by, propagated_at FROM project_service_enablements WHERE project_id = $1 AND service_name = $2`,
		projectID, serviceName,
	).Scan(&e.ProjectID, &e.ServiceName, &e.EnabledAt, &e.EnabledBy, &e.PropagatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServiceEnablement{}, ErrNotFound
	}
	if err != nil {
		return ServiceEnablement{}, fmt.Errorf("projectrepo: get service enablement: %w", err)
	}
	return e, nil
}

// ListPendingPropagation returns up to limit Projects holding an enablement IAM
// has not been seen to apply.
func (r *ServiceEnablementRepository) ListPendingPropagation(ctx context.Context, limit int) ([]string, error) {
	rows, err := r.db.Query(ctx,
		`SELECT DISTINCT project_id FROM project_service_enablements WHERE propagated_at IS NULL LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: list pending propagation: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("projectrepo: list pending propagation: %w", err)
	}
	return ids, nil
}

// MarkPropagated stamps at on the Project's unstamped enablements that
// appliedVersion, the version IAM holds, covers.
func (r *ServiceEnablementRepository) MarkPropagated(ctx context.Context, projectID string, appliedVersion int64, at time.Time) error {
	_, err := r.db.Exec(ctx,
		`UPDATE project_service_enablements SET propagated_at = $3
		 WHERE project_id = $1 AND propagated_at IS NULL AND services_version <= $2`, projectID, appliedVersion, at)
	if err != nil {
		return fmt.Errorf("projectrepo: mark services propagated: %w", err)
	}
	return nil
}
