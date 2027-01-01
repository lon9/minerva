package meteringrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Sample is one usage_samples row: a snapshot-type meter's value for a project
// at sampled_at (the source's own measurement time, so a measurement is never
// counted twice).
type Sample struct {
	ProjectID      string
	Meter          string
	SampledAt      time.Time
	OrganizationID string
	Value          int64
}

// SampleRepository is the usage_samples repository.
type SampleRepository struct {
	pool *pgxpool.Pool
}

// NewSampleRepository wires a SampleRepository.
func NewSampleRepository(pool *pgxpool.Pool) *SampleRepository {
	return &SampleRepository{pool: pool}
}

// Append stores samples; a sample with an existing (project, meter, sampled_at)
// is ignored, which is what de-duplicates a measurement observed twice.
func (r *SampleRepository) Append(ctx context.Context, samples []Sample) error {
	if len(samples) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, s := range samples {
		batch.Queue(`
			INSERT INTO usage_samples (project_id, meter, sampled_at, organization_id, value)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (project_id, meter, sampled_at) DO NOTHING`,
			s.ProjectID, s.Meter, s.SampledAt, s.OrganizationID, s.Value)
	}
	results := r.pool.SendBatch(ctx, batch)
	for range samples {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return fmt.Errorf("meteringrepo: append sample: %w", err)
		}
	}
	if err := results.Close(); err != nil {
		return fmt.Errorf("meteringrepo: append samples: %w", err)
	}
	return nil
}

// List returns meter's samples with sampled_at in [from, to), oldest first.
func (r *SampleRepository) List(ctx context.Context, meter string, from, to time.Time) ([]Sample, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT project_id, meter, sampled_at, organization_id, value::bigint
		FROM usage_samples
		WHERE meter = $1 AND sampled_at >= $2 AND sampled_at < $3
		ORDER BY sampled_at, project_id`, meter, from, to)
	if err != nil {
		return nil, fmt.Errorf("meteringrepo: list samples: %w", err)
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Sample, error) {
		var s Sample
		err := row.Scan(&s.ProjectID, &s.Meter, &s.SampledAt, &s.OrganizationID, &s.Value)
		return s, err
	})
}

// DeleteBefore removes samples older than cutoff and returns how many.
func (r *SampleRepository) DeleteBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM usage_samples WHERE sampled_at < $1`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("meteringrepo: delete samples: %w", err)
	}
	return tag.RowsAffected(), nil
}
