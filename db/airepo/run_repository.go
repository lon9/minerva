package airepo

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Run statuses (ai_runs.status).
const (
	RunRunning       = "running"
	RunSucceeded     = "succeeded"
	RunFailed        = "failed"
	RunLimitExceeded = "limit_exceeded"
)

// Run is one ai_runs row. CredentialID is empty once the credential is deleted.
type Run struct {
	ID           string
	ProjectID    string
	Feature      string
	OnBehalfOf   string
	CredentialID string
	Status       string
	Steps        int
	InputTokens  int64
	OutputTokens int64
	StartedAt    time.Time
	FinishedAt   *time.Time
	ErrorCode    string
}

// RunOutcome is what Finish records. Status must not be RunRunning.
type RunOutcome struct {
	Status       string
	Steps        int
	InputTokens  int64
	OutputTokens int64
	ErrorCode    string
}

// RunRepository reads and writes ai_runs.
type RunRepository struct {
	db *pgxpool.Pool
}

// NewRunRepository returns a repository backed by db.
func NewRunRepository(db *pgxpool.Pool) *RunRepository {
	return &RunRepository{db: db}
}

// Start inserts a running run and returns it. An empty ID is generated.
func (r *RunRepository) Start(ctx context.Context, run Run) (Run, error) {
	if run.ID == "" {
		run.ID = uuid.New().String()
	}
	_, err := r.db.Exec(ctx, `
		INSERT INTO ai_runs (id, project_id, feature, on_behalf_of, credential_id)
		VALUES ($1, $2, $3, $4, NULLIF($5, '')::uuid)`,
		run.ID, run.ProjectID, run.Feature, run.OnBehalfOf, run.CredentialID)
	if err != nil {
		return Run{}, mapRunWriteError(err, "start run")
	}
	return r.Get(ctx, run.ID)
}

// Finish records the outcome of a running run. It returns ErrNotFound when the
// run does not exist or already finished, so an outcome is never overwritten.
func (r *RunRepository) Finish(ctx context.Context, id string, o RunOutcome, at time.Time) error {
	if o.Status == RunRunning {
		return ErrInvalid
	}
	tag, err := r.db.Exec(ctx, `
		UPDATE ai_runs SET status = $2, steps = $3, input_tokens = $4, output_tokens = $5,
			error_code = $6, finished_at = $7
		WHERE id = $1 AND status = 'running'`,
		id, o.Status, o.Steps, o.InputTokens, o.OutputTokens, o.ErrorCode, at.UTC())
	if err != nil {
		return mapRunWriteError(err, "finish run")
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Get returns the run with the given id.
func (r *RunRepository) Get(ctx context.Context, id string) (Run, error) {
	var run Run
	err := r.db.QueryRow(ctx, `
		SELECT id::text, project_id::text, feature, on_behalf_of,
			COALESCE(credential_id::text, ''), status, steps, input_tokens, output_tokens,
			started_at, finished_at, error_code
		FROM ai_runs WHERE id = $1`, id).Scan(
		&run.ID, &run.ProjectID, &run.Feature, &run.OnBehalfOf,
		&run.CredentialID, &run.Status, &run.Steps, &run.InputTokens, &run.OutputTokens,
		&run.StartedAt, &run.FinishedAt, &run.ErrorCode)
	if err != nil {
		return Run{}, notFoundOr(err, "get run")
	}
	return run, nil
}

// mapRunWriteError maps a CHECK violation to ErrInvalid and wraps the rest.
func mapRunWriteError(err error, what string) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == checkViolation {
		return ErrInvalid
	}
	return fmt.Errorf("airepo: %s: %w", what, err)
}
