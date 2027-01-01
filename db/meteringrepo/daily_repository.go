package meteringrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

// DailyRow is one usage_daily row. Complete is true only when all 24 hours were
// complete; otherwise IncompleteHours says how many were missing and Quantity
// is the sum of the complete hours.
type DailyRow struct {
	ProjectID       string
	ClusterID       string
	Service         string
	Meter           string
	PeriodDay       time.Time
	OrganizationID  string
	Quantity        *decimal.Decimal
	Unit            string
	Complete        bool
	IncompleteHours int
}

// DailyRepository is the usage_daily repository.
type DailyRepository struct {
	pool *pgxpool.Pool
}

// NewDailyRepository wires a DailyRepository.
func NewDailyRepository(pool *pgxpool.Pool) *DailyRepository {
	return &DailyRepository{pool: pool}
}

// Upsert writes rows, replacing any row with the same primary key.
func (r *DailyRepository) Upsert(ctx context.Context, rows []DailyRow) error {
	if len(rows) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, row := range rows {
		batch.Queue(`
			INSERT INTO usage_daily
			  (project_id, cluster_id, service, meter, period_day, organization_id,
			   quantity, unit, complete, incomplete_hours)
			VALUES ($1, $2, $3, $4, $5::date, $6, $7::numeric, $8, $9, $10)
			ON CONFLICT (project_id, service, meter, cluster_id, period_day) DO UPDATE SET
			  organization_id = EXCLUDED.organization_id,
			  quantity = EXCLUDED.quantity,
			  unit = EXCLUDED.unit,
			  complete = EXCLUDED.complete,
			  incomplete_hours = EXCLUDED.incomplete_hours`,
			row.ProjectID, row.ClusterID, row.Service, row.Meter, row.PeriodDay, row.OrganizationID,
			quantityText(row.Quantity), row.Unit, row.Complete, row.IncompleteHours)
	}
	results := r.pool.SendBatch(ctx, batch)
	for range rows {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return fmt.Errorf("meteringrepo: upsert daily: %w", err)
		}
	}
	if err := results.Close(); err != nil {
		return fmt.Errorf("meteringrepo: upsert daily: %w", err)
	}
	return nil
}

// List returns projectID's rows with period_day in [from, to), oldest first.
func (r *DailyRepository) List(ctx context.Context, projectID string, from, to time.Time) ([]DailyRow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT project_id, cluster_id, service, meter, period_day, organization_id,
		       quantity::text, unit, complete, incomplete_hours
		FROM usage_daily
		WHERE project_id = $1 AND period_day >= $2::date AND period_day < $3::date
		ORDER BY period_day, service, meter, cluster_id`, projectID, from, to)
	if err != nil {
		return nil, fmt.Errorf("meteringrepo: list daily: %w", err)
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DailyRow, error) {
		var d DailyRow
		var q *string
		var hours int16
		if err := row.Scan(&d.ProjectID, &d.ClusterID, &d.Service, &d.Meter, &d.PeriodDay,
			&d.OrganizationID, &q, &d.Unit, &d.Complete, &hours); err != nil {
			return DailyRow{}, err
		}
		d.IncompleteHours = int(hours)
		var err error
		d.Quantity, err = parseQuantity(q)
		return d, err
	})
}

// RollupDay computes the usage_daily rows of the UTC day containing day from
// usage_hourly and upserts them, returning how many series it wrote. Quantity
// is the sum of the complete hours (NULL when none was complete, never 0);
// every incomplete hour is counted in incomplete_hours and makes the day
// incomplete. The organization is the latest one a complete hour carried, so a
// Project that moved during the day is attributed to its newest Organization.
// It reads only what is stored: the caller decides the day is settled.
func (r *DailyRepository) RollupDay(ctx context.Context, day time.Time) (int64, error) {
	start := time.Date(day.UTC().Year(), day.UTC().Month(), day.UTC().Day(), 0, 0, 0, 0, time.UTC)
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO usage_daily
		  (project_id, cluster_id, service, meter, period_day, organization_id,
		   quantity, unit, complete, incomplete_hours)
		SELECT project_id, cluster_id, service, meter, $1::timestamptz::date,
		       (array_agg(organization_id ORDER BY complete DESC, period_start DESC))[1],
		       sum(quantity),
		       (array_agg(unit ORDER BY period_start DESC))[1],
		       count(*) FILTER (WHERE NOT complete) = 0,
		       count(*) FILTER (WHERE NOT complete)
		FROM usage_hourly
		WHERE period_start >= $1 AND period_start < $1::timestamptz + interval '1 day'
		GROUP BY project_id, cluster_id, service, meter
		ON CONFLICT (project_id, service, meter, cluster_id, period_day) DO UPDATE SET
		  organization_id = EXCLUDED.organization_id,
		  quantity = EXCLUDED.quantity,
		  unit = EXCLUDED.unit,
		  complete = EXCLUDED.complete,
		  incomplete_hours = EXCLUDED.incomplete_hours`, start)
	if err != nil {
		return 0, fmt.Errorf("meteringrepo: rollup day %s: %w", start.Format("2006-01-02"), err)
	}
	return tag.RowsAffected(), nil
}
