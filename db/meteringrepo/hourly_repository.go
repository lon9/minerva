package meteringrepo

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

const partitionPrefix = "usage_hourly_"

// HourlyRow is one usage_hourly row. Quantity is nil exactly when Complete is
// false (a missing hour is never stored as 0).
type HourlyRow struct {
	ProjectID      string
	ClusterID      string
	Service        string
	Meter          string
	PeriodStart    time.Time
	OrganizationID string
	Quantity       *decimal.Decimal
	Unit           string
	Complete       bool
	ClosedAt       *time.Time
	CollectedAt    time.Time
}

const upsertHourlySQL = `
	INSERT INTO usage_hourly
	  (project_id, cluster_id, service, meter, period_start, organization_id,
	   quantity, unit, complete, collected_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7::numeric, $8, $9, $10)
	ON CONFLICT (project_id, service, meter, cluster_id, period_start) DO UPDATE SET
	  organization_id = EXCLUDED.organization_id,
	  quantity        = EXCLUDED.quantity,
	  unit            = EXCLUDED.unit,
	  complete        = EXCLUDED.complete,
	  collected_at    = EXCLUDED.collected_at
	WHERE usage_hourly.closed_at IS NULL`

// HourlyRepository is the usage_hourly repository.
type HourlyRepository struct {
	pool *pgxpool.Pool
}

// NewHourlyRepository wires an HourlyRepository.
func NewHourlyRepository(pool *pgxpool.Pool) *HourlyRepository {
	return &HourlyRepository{pool: pool}
}

// Upsert writes rows, replacing an existing row with the same primary key
// unless that row is already closed (closed_at set): a closed hour is
// immutable, so a late or repeated collection can never change it. Every row
// is written in one transaction.
func (r *HourlyRepository) Upsert(ctx context.Context, rows []HourlyRow) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("meteringrepo: begin upsert hourly: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	batch := &pgx.Batch{}
	for _, row := range rows {
		batch.Queue(upsertHourlySQL,
			row.ProjectID, row.ClusterID, row.Service, row.Meter, row.PeriodStart, row.OrganizationID,
			quantityText(row.Quantity), row.Unit, row.Complete, row.CollectedAt)
	}
	// One round trip for all rows; the first failing statement aborts the
	// transaction, so no partial hour is left behind.
	results := tx.SendBatch(ctx, batch)
	for range rows {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return fmt.Errorf("meteringrepo: upsert hourly: %w", err)
		}
	}
	if err := results.Close(); err != nil {
		return fmt.Errorf("meteringrepo: upsert hourly: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("meteringrepo: commit upsert hourly: %w", err)
	}
	return nil
}

// List returns projectID's rows with period_start in [from, to), oldest first.
func (r *HourlyRepository) List(ctx context.Context, projectID string, from, to time.Time) ([]HourlyRow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT project_id, cluster_id, service, meter, period_start, organization_id,
		       quantity::text, unit, complete, closed_at, collected_at
		FROM usage_hourly
		WHERE project_id = $1 AND period_start >= $2 AND period_start < $3
		ORDER BY period_start, service, meter, cluster_id`, projectID, from, to)
	if err != nil {
		return nil, fmt.Errorf("meteringrepo: list hourly: %w", err)
	}
	defer rows.Close()
	return pgx.CollectRows(rows, scanHourly)
}

// ListPeriod returns every row of the given meters whose period_start is
// exactly periodStart, across projects. It is what the collector compares
// adjacent hours with when it closes a gap.
func (r *HourlyRepository) ListPeriod(ctx context.Context, periodStart time.Time, meters []string) ([]HourlyRow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT project_id, cluster_id, service, meter, period_start, organization_id,
		       quantity::text, unit, complete, closed_at, collected_at
		FROM usage_hourly
		WHERE period_start = $1 AND meter = ANY($2)
		ORDER BY project_id, service, meter, cluster_id`, periodStart, meters)
	if err != nil {
		return nil, fmt.Errorf("meteringrepo: list period: %w", err)
	}
	defer rows.Close()
	return pgx.CollectRows(rows, scanHourly)
}

// CloseBefore stamps closed_at = now on every open row whose hour started
// before periodEnd, and returns how many it closed. Callers pass the end of the
// late-tolerance window so that rows still inside it stay rewritable.
func (r *HourlyRepository) CloseBefore(ctx context.Context, periodEnd, now time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE usage_hourly SET closed_at = $2 WHERE closed_at IS NULL AND period_start < $1`,
		periodEnd, now)
	if err != nil {
		return 0, fmt.Errorf("meteringrepo: close hourly: %w", err)
	}
	return tag.RowsAffected(), nil
}

func scanHourly(row pgx.CollectableRow) (HourlyRow, error) {
	var h HourlyRow
	var q *string
	if err := row.Scan(&h.ProjectID, &h.ClusterID, &h.Service, &h.Meter, &h.PeriodStart,
		&h.OrganizationID, &q, &h.Unit, &h.Complete, &h.ClosedAt, &h.CollectedAt); err != nil {
		return HourlyRow{}, err
	}
	var err error
	h.Quantity, err = parseQuantity(q)
	return h, err
}

// monthStart truncates t to the first instant of its UTC month.
func monthStart(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// EnsurePartitions creates the monthly usage_hourly partitions covering
// [from, to] (inclusive, by UTC month). It is idempotent.
func (r *HourlyRepository) EnsurePartitions(ctx context.Context, from, to time.Time) error {
	for m := monthStart(from); !m.After(to); m = m.AddDate(0, 1, 0) {
		next := m.AddDate(0, 1, 0)
		// DDL cannot take bind parameters; both bounds and the name are built
		// from time values only, never from caller strings.
		stmt := fmt.Sprintf(
			`CREATE TABLE IF NOT EXISTS %s%s PARTITION OF usage_hourly FOR VALUES FROM ('%s') TO ('%s')`,
			partitionPrefix, m.Format("200601"), m.Format(time.RFC3339), next.Format(time.RFC3339))
		if _, err := r.pool.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("meteringrepo: ensure partition %s: %w", m.Format("2006-01"), err)
		}
	}
	return nil
}

// DropPartitionsBefore drops every monthly partition that lies entirely before
// cutoff (its end <= cutoff) and returns how many it dropped. Whole partitions
// are dropped, never rows deleted. A month in which any (series, day) has
// hourly rows but no usage_daily row is kept: the hourly data is the only copy
// until the rollup is done.
func (r *HourlyRepository) DropPartitionsBefore(ctx context.Context, cutoff time.Time) (int, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
		WHERE i.inhparent = 'usage_hourly'::regclass`)
	if err != nil {
		return 0, fmt.Errorf("meteringrepo: list partitions: %w", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, fmt.Errorf("meteringrepo: read partitions: %w", err)
	}
	sort.Strings(names)
	dropped := 0
	for _, name := range names {
		month, err := time.Parse("200601", strings.TrimPrefix(name, partitionPrefix))
		if err != nil {
			continue // not one of ours
		}
		if month.AddDate(0, 1, 0).After(cutoff) {
			continue
		}
		// name comes from the catalog and parsed as a month above.
		pending, err := r.hasUnrolledDays(ctx, month)
		if err != nil {
			return dropped, err
		}
		if pending {
			continue
		}
		if _, err := r.pool.Exec(ctx, "DROP TABLE "+pgx.Identifier{name}.Sanitize()); err != nil {
			return dropped, fmt.Errorf("meteringrepo: drop partition %s: %w", name, err)
		}
		dropped++
	}
	return dropped, nil
}

// hasUnrolledDays reports whether month holds hourly rows of a (series, UTC
// day) that has no usage_daily row yet.
func (r *HourlyRepository) hasUnrolledDays(ctx context.Context, month time.Time) (bool, error) {
	var pending bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
		  SELECT 1 FROM usage_hourly h
		  WHERE h.period_start >= $1 AND h.period_start < $2
		    AND NOT EXISTS (
		      SELECT 1 FROM usage_daily d
		      WHERE d.project_id = h.project_id AND d.cluster_id = h.cluster_id
		        AND d.service = h.service AND d.meter = h.meter
		        AND d.period_day = (h.period_start AT TIME ZONE 'UTC')::date))`,
		month, month.AddDate(0, 1, 0)).Scan(&pending)
	if err != nil {
		return false, fmt.Errorf("meteringrepo: check rollup of %s: %w", month.Format("2006-01"), err)
	}
	return pending, nil
}
