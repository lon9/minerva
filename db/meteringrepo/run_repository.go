package meteringrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RunStatus is the outcome of one (source, period) collection.
type RunStatus string

const (
	// RunOK means the source was collected for the period.
	RunOK RunStatus = "ok"
	// RunFailed means the source could not be collected; nothing was written.
	RunFailed RunStatus = "failed"
	// RunGap means the period stayed uncollectable past the late-tolerance
	// window and was closed with quantity=NULL, complete=false rows.
	RunGap RunStatus = "gap"
)

// CollectorRun is one collector_runs row.
type CollectorRun struct {
	Source      string
	PeriodStart time.Time
	Status      RunStatus
	Attempts    int
	LastError   string
	UpdatedAt   time.Time
}

// CollectorRunRepository is the collector_runs repository.
type CollectorRunRepository struct {
	pool *pgxpool.Pool
}

// NewCollectorRunRepository wires a CollectorRunRepository.
func NewCollectorRunRepository(pool *pgxpool.Pool) *CollectorRunRepository {
	return &CollectorRunRepository{pool: pool}
}

// Record upserts the outcome of (source, periodStart), counting the attempt.
func (r *CollectorRunRepository) Record(ctx context.Context, source string, periodStart time.Time, status RunStatus, lastError string, now time.Time) error {
	if status != RunOK && status != RunFailed && status != RunGap {
		return fmt.Errorf("meteringrepo: unknown run status %q", status)
	}
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO collector_runs (source, period_start, status, attempts, last_error, updated_at)
		VALUES ($1, $2, $3, 1, $4, $5)
		ON CONFLICT (source, period_start) DO UPDATE SET
		  status = EXCLUDED.status,
		  attempts = collector_runs.attempts + 1,
		  last_error = EXCLUDED.last_error,
		  updated_at = EXCLUDED.updated_at`,
		source, periodStart, string(status), lastError, now); err != nil {
		return fmt.Errorf("meteringrepo: record collector run: %w", err)
	}
	return nil
}

// Get returns the run for (source, periodStart), or ErrNotFound.
func (r *CollectorRunRepository) Get(ctx context.Context, source string, periodStart time.Time) (CollectorRun, error) {
	var run CollectorRun
	var status string
	err := r.pool.QueryRow(ctx, `
		SELECT source, period_start, status, attempts, last_error, updated_at
		FROM collector_runs WHERE source = $1 AND period_start = $2`, source, periodStart).
		Scan(&run.Source, &run.PeriodStart, &status, &run.Attempts, &run.LastError, &run.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return CollectorRun{}, ErrNotFound
	}
	if err != nil {
		return CollectorRun{}, fmt.Errorf("meteringrepo: get collector run: %w", err)
	}
	run.Status = RunStatus(status)
	return run, nil
}

// FailedSources returns, in byte order, the sources starting with prefix whose
// run for periodStart is failed. The prefix is matched literally.
func (r *CollectorRunRepository) FailedSources(ctx context.Context, prefix string, periodStart time.Time) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT source FROM collector_runs
		WHERE starts_with(source, $1) AND period_start = $2 AND status = 'failed'
		ORDER BY source COLLATE "C"`, prefix, periodStart)
	if err != nil {
		return nil, fmt.Errorf("meteringrepo: list failed sources: %w", err)
	}
	defer rows.Close()
	sources, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("meteringrepo: read failed sources: %w", err)
	}
	return sources, nil
}
