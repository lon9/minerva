package meteringrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

// ProjectMeterTotal is one (project, meter) sum over a range of days. Quantity adds up the
// complete days only and is nil when none was complete (never 0); IncompleteHours counts the
// hours that were missing.
type ProjectMeterTotal struct {
	ProjectID       string
	OrganizationID  string
	Meter           string
	Unit            string
	Quantity        *decimal.Decimal
	IncompleteHours int
}

// OrganizationTotals sums usage_daily per (project, meter) over [from, to) for one
// organization, services and clusters merged. meters narrows the meters; empty means all.
// Rows are ordered by project, then meter.
func (r *DailyRepository) OrganizationTotals(ctx context.Context, organizationID string, from, to time.Time, meters []string) ([]ProjectMeterTotal, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT project_id, organization_id, meter, max(unit), sum(quantity)::text, sum(incomplete_hours)::int
		FROM usage_daily
		WHERE organization_id = $1 AND period_day >= $2::date AND period_day < $3::date
		  AND (coalesce(cardinality($4::text[]), 0) = 0 OR meter = ANY($4))
		GROUP BY project_id, organization_id, meter
		ORDER BY project_id, meter`, organizationID, from, to, meters)
	if err != nil {
		return nil, fmt.Errorf("meteringrepo: organization totals: %w", err)
	}
	defer rows.Close()
	return pgx.CollectRows(rows, scanProjectMeterTotal)
}

// TopProjects sums one meter per project over [from, to) and returns a page ordered by
// quantity (largest first, projects without a quantity last), then project id.
func (r *DailyRepository) TopProjects(ctx context.Context, meter string, from, to time.Time, limit, offset int) ([]ProjectMeterTotal, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT project_id, (array_agg(organization_id ORDER BY period_day DESC))[1], meter, max(unit),
		       sum(quantity)::text, sum(incomplete_hours)::int
		FROM usage_daily
		WHERE meter = $1 AND period_day >= $2::date AND period_day < $3::date
		GROUP BY project_id, meter
		ORDER BY sum(quantity) DESC NULLS LAST, project_id
		LIMIT $4 OFFSET $5`, meter, from, to, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("meteringrepo: top projects: %w", err)
	}
	defer rows.Close()
	return pgx.CollectRows(rows, scanProjectMeterTotal)
}

func scanProjectMeterTotal(row pgx.CollectableRow) (ProjectMeterTotal, error) {
	var t ProjectMeterTotal
	var q *string
	if err := row.Scan(&t.ProjectID, &t.OrganizationID, &t.Meter, &t.Unit, &q, &t.IncompleteHours); err != nil {
		return ProjectMeterTotal{}, err
	}
	var err error
	t.Quantity, err = parseQuantity(q)
	return t, err
}

// ExportFilter selects the rows of an export: [From, To) on the table's period column, and
// optionally one organization and/or one project.
type ExportFilter struct {
	From, To       time.Time
	OrganizationID string
	ProjectID      string
}

// ExportKey is the primary key of an exported row, in primary-key order. The next page of an
// export starts strictly after it.
type ExportKey struct {
	ProjectID, Service, Meter, ClusterID string
	Period                               time.Time
}

// ExportRow is a usage_hourly or usage_daily row as an export carries it. Period is the start
// of the hour or the UTC day. IncompleteHours is only meaningful for daily rows.
type ExportRow struct {
	ProjectID       string
	ClusterID       string
	Service         string
	Meter           string
	Period          time.Time
	OrganizationID  string
	Quantity        *decimal.Decimal
	Unit            string
	Complete        bool
	IncompleteHours int
}

// Key returns the row's primary key.
func (e ExportRow) Key() ExportKey {
	return ExportKey{ProjectID: e.ProjectID, Service: e.Service, Meter: e.Meter, ClusterID: e.ClusterID, Period: e.Period}
}

// Export returns up to limit usage_daily rows in primary-key order, strictly after `after`
// (nil for the first page). Keyset paging keeps every page cheap however large the export is.
func (r *DailyRepository) Export(ctx context.Context, f ExportFilter, after *ExportKey, limit int) ([]ExportRow, error) {
	return exportRows(ctx, r.pool, `
		SELECT project_id, cluster_id, service, meter, period_day::timestamptz, organization_id,
		       quantity::text, unit, complete, incomplete_hours::int
		FROM usage_daily
		WHERE period_day >= $1::date AND period_day < $2::date
		  AND ($3 = '' OR organization_id = $3) AND ($4 = '' OR project_id = $4)
		  AND ($5::boolean = false OR (project_id, service, meter, cluster_id, period_day) > ($6, $7, $8, $9, $10::timestamptz::date))
		ORDER BY project_id, service, meter, cluster_id, period_day
		LIMIT $11`, f, after, limit)
}

// Export returns up to limit usage_hourly rows in primary-key order, strictly after `after`.
func (r *HourlyRepository) Export(ctx context.Context, f ExportFilter, after *ExportKey, limit int) ([]ExportRow, error) {
	return exportRows(ctx, r.pool, `
		SELECT project_id, cluster_id, service, meter, period_start, organization_id,
		       quantity::text, unit, complete, 0
		FROM usage_hourly
		WHERE period_start >= $1 AND period_start < $2
		  AND ($3 = '' OR organization_id = $3) AND ($4 = '' OR project_id = $4)
		  AND ($5::boolean = false OR (project_id, service, meter, cluster_id, period_start) > ($6, $7, $8, $9, $10))
		ORDER BY project_id, service, meter, cluster_id, period_start
		LIMIT $11`, f, after, limit)
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func exportRows(ctx context.Context, q querier, sql string, f ExportFilter, after *ExportKey, limit int) ([]ExportRow, error) {
	var k ExportKey
	if after != nil {
		k = *after
	}
	rows, err := q.Query(ctx, sql, f.From, f.To, f.OrganizationID, f.ProjectID,
		after != nil, k.ProjectID, k.Service, k.Meter, k.ClusterID, k.Period, limit)
	if err != nil {
		return nil, fmt.Errorf("meteringrepo: export usage: %w", err)
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ExportRow, error) {
		var e ExportRow
		var qty *string
		if err := row.Scan(&e.ProjectID, &e.ClusterID, &e.Service, &e.Meter, &e.Period, &e.OrganizationID,
			&qty, &e.Unit, &e.Complete, &e.IncompleteHours); err != nil {
			return ExportRow{}, err
		}
		var err error
		e.Quantity, err = parseQuantity(qty)
		e.Period = e.Period.UTC()
		return e, err
	})
}

// ListSince returns every run whose period starts at or after since, ordered by source then
// period.
func (r *CollectorRunRepository) ListSince(ctx context.Context, since time.Time) ([]CollectorRun, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT source, period_start, status, attempts, last_error, updated_at
		FROM collector_runs
		WHERE period_start >= $1
		ORDER BY source COLLATE "C", period_start`, since)
	if err != nil {
		return nil, fmt.Errorf("meteringrepo: list collector runs: %w", err)
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (CollectorRun, error) {
		var run CollectorRun
		var status string
		if err := row.Scan(&run.Source, &run.PeriodStart, &status, &run.Attempts, &run.LastError, &run.UpdatedAt); err != nil {
			return CollectorRun{}, err
		}
		run.Status = RunStatus(status)
		return run, nil
	})
}
