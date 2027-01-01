package projectrepo

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrTaskNotFailed is returned by RetryFailedTask and SkipFailedTask when the
// task exists but is not FAILED: only a FAILED task is an operator's to move.
var ErrTaskNotFailed = errors.New("projectrepo: deletion task is not FAILED")

// TaskState is the state of one project_deletion_tasks row (ADR-0074
// Decision 2 and addendum d).
type TaskState string

const (
	TaskPending    TaskState = "PENDING"
	TaskInProgress TaskState = "IN_PROGRESS"
	TaskDone       TaskState = "DONE"
	TaskFailed     TaskState = "FAILED"
	// TaskSkipped: an operator explicitly skipped a FAILED task. It counts
	// like DONE for ordering and completion.
	TaskSkipped TaskState = "SKIPPED"
)

// Terminal reports whether the task no longer blocks the cascade (DONE or
// SKIPPED).
func (s TaskState) Terminal() bool { return s == TaskDone || s == TaskSkipped }

// DeletionTask is one service's cleanup of one Project.
type DeletionTask struct {
	ProjectID   string
	ServiceName string
	State       TaskState
	Attempts    int
	LastError   string
	// SkippedBy is the principal ID of the operator who skipped the task and
	// SkipReason their stated reason; both are empty unless State is SKIPPED.
	SkippedBy  string
	SkipReason string
	UpdatedAt  time.Time
	// InProgressSince is when the task first answered IN_PROGRESS in its
	// current run; nil in every other state. UpdatedAt moves on every poll, so
	// only this can tell how long a service has been "still working".
	InProgressSince *time.Time
}

// DeletionTaskRepository is project_deletion_tasks.
type DeletionTaskRepository struct {
	db querier
}

func NewDeletionTaskRepository(db querier) *DeletionTaskRepository {
	return &DeletionTaskRepository{db: db}
}

// EnsureTasks idempotently inserts a PENDING task for each service; tasks that
// already exist keep their progress.
func (r *DeletionTaskRepository) EnsureTasks(ctx context.Context, projectID string, services []string) error {
	if len(services) == 0 {
		return nil
	}
	_, err := r.db.Exec(ctx,
		`INSERT INTO project_deletion_tasks (project_id, service_name)
		 SELECT $1, unnest($2::text[]) ON CONFLICT DO NOTHING`, projectID, services)
	if err != nil {
		return fmt.Errorf("projectrepo: ensure deletion tasks: %w", err)
	}
	return nil
}

// ListTasks returns the Project's tasks ordered by service_name.
func (r *DeletionTaskRepository) ListTasks(ctx context.Context, projectID string) ([]DeletionTask, error) {
	rows, err := r.db.Query(ctx,
		`SELECT project_id, service_name, state, attempts, last_error, skipped_by, skip_reason, updated_at, in_progress_since
		 FROM project_deletion_tasks WHERE project_id = $1 ORDER BY service_name`, projectID)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: list deletion tasks: %w", err)
	}
	defer rows.Close()

	var tasks []DeletionTask
	for rows.Next() {
		var t DeletionTask
		if err := rows.Scan(&t.ProjectID, &t.ServiceName, &t.State, &t.Attempts, &t.LastError, &t.SkippedBy, &t.SkipReason, &t.UpdatedAt, &t.InProgressSince); err != nil {
			return nil, fmt.Errorf("projectrepo: scan deletion task: %w", err)
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("projectrepo: list deletion tasks: %w", err)
	}
	return tasks, nil
}

// UpdateTask records a task's state, attempts and last error and stamps
// updated_at. Returns ErrNotFound if the task does not exist.
func (r *DeletionTaskRepository) UpdateTask(ctx context.Context, projectID, serviceName string, state TaskState, attempts int, lastError string) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE project_deletion_tasks
		 SET state = $3, attempts = $4, last_error = $5, updated_at = clock_timestamp(),
		     in_progress_since = CASE WHEN $3 = 'IN_PROGRESS'
		                              THEN COALESCE(in_progress_since, clock_timestamp()) END
		 WHERE project_id = $1 AND service_name = $2`,
		projectID, serviceName, string(state), attempts, lastError)
	if err != nil {
		return fmt.Errorf("projectrepo: update deletion task: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RetryFailedTask puts a FAILED task back to PENDING with its attempts and
// last error cleared, so the driver loop runs it again (ADR-0077 Decision 1).
// Returns ErrNotFound if the task does not exist and ErrTaskNotFailed if it is
// in any other state.
func (r *DeletionTaskRepository) RetryFailedTask(ctx context.Context, projectID, serviceName string) error {
	return r.moveFailedTask(ctx, projectID, serviceName,
		`UPDATE project_deletion_tasks
		 SET state = 'PENDING', attempts = 0, last_error = '', in_progress_since = NULL, updated_at = clock_timestamp()
		 WHERE project_id = $1 AND service_name = $2 AND state = 'FAILED'`)
}

// SkipFailedTask marks a FAILED task SKIPPED, which counts like DONE for
// ordering and completion (ADR-0074 addendum d). The attempts and last error
// are kept as the record of why an operator had to step in, next to who
// skipped it and why. Returns ErrNotFound if the task does not exist and
// ErrTaskNotFailed if it is in any other state.
func (r *DeletionTaskRepository) SkipFailedTask(ctx context.Context, projectID, serviceName, skippedBy, reason string) error {
	return r.moveFailedTask(ctx, projectID, serviceName,
		`UPDATE project_deletion_tasks
		 SET state = 'SKIPPED', skipped_by = $3, skip_reason = $4, updated_at = clock_timestamp()
		 WHERE project_id = $1 AND service_name = $2 AND state = 'FAILED'`, skippedBy, reason)
}

// moveFailedTask runs an UPDATE guarded by state = 'FAILED'. The guard is in
// the statement, so a task the driver moved meanwhile is never overwritten;
// zero affected rows is then told apart as missing versus not FAILED.
func (r *DeletionTaskRepository) moveFailedTask(ctx context.Context, projectID, serviceName, update string, args ...any) error {
	tag, err := r.db.Exec(ctx, update, append([]any{projectID, serviceName}, args...)...)
	if err != nil {
		return fmt.Errorf("projectrepo: move failed deletion task: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	var exists bool
	err = r.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM project_deletion_tasks WHERE project_id = $1 AND service_name = $2)`,
		projectID, serviceName).Scan(&exists)
	if err != nil {
		return fmt.Errorf("projectrepo: check deletion task: %w", err)
	}
	if !exists {
		return ErrNotFound
	}
	return ErrTaskNotFailed
}
