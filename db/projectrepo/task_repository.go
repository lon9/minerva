package projectrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// pgInvalidTextRepresentation is the SQLSTATE of an id that is not a UUID.
const pgInvalidTextRepresentation = "22P02"

func isInvalidUUID(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgInvalidTextRepresentation
}

// ErrTaskNotOpen is returned when an operation needs a Task that is open and
// unexpired, and the named one is not (or does not belong to the Project).
var ErrTaskNotOpen = errors.New("projectrepo: task is not open")

// TaskExpiryWarningLead is how long before a task expires its creator is
// warned. A task whose expiry is set no further away than this is not warned
// about: whoever set it has just been told.
const TaskExpiryWarningLead = time.Hour

// TaskLifecycle is the lifecycle state of a Task (ADR-0157).
type TaskLifecycle string

const (
	TaskActive  TaskLifecycle = "ACTIVE"
	TaskClosing TaskLifecycle = "CLOSING"
	TaskClosed  TaskLifecycle = "CLOSED"
)

// Task mirrors one row of the tasks table.
type Task struct {
	ID           string
	ProjectID    string
	ParentTaskID string
	Description  string
	CreatedBy    string
	ClientID     string
	CreatedAt    time.Time
	ExpireTime   time.Time
	State        TaskLifecycle
	// CloseTime is when the cleanup finished.
	CloseTime *time.Time
	// CleanupMessage, CleanupBlocked and CleanupAttempts describe the last
	// failed cleanup of a CLOSING task.
	CleanupMessage  string
	CleanupBlocked  bool
	CleanupAttempts int
	// ClusterID is the workload cluster of the owning Project (ADR-0097),
	// which holds what the Task's Environments ran.
	ClusterID string
}

// NewTask is what Create stores.
type NewTask struct {
	// ID optionally fixes the Task's id; a second Create of it is ErrTaskExists.
	ID           string
	ProjectID    string
	ParentTaskID string
	Description  string
	CreatedBy    string
	ClientID     string
	ExpireTime   time.Time
}

const taskColumns = `id, project_id, COALESCE(parent_task_id::text, ''), description, created_by, client_id,
	created_at, expire_time, state, close_time, cleanup_message, cleanup_blocked, cleanup_attempts,
	(SELECT cluster_id FROM projects WHERE projects.id = tasks.project_id)`

func scanTask(row pgx.Row) (Task, error) {
	var t Task
	err := row.Scan(&t.ID, &t.ProjectID, &t.ParentTaskID, &t.Description, &t.CreatedBy, &t.ClientID,
		&t.CreatedAt, &t.ExpireTime, &t.State, &t.CloseTime, &t.CleanupMessage, &t.CleanupBlocked, &t.CleanupAttempts, &t.ClusterID)
	return t, err
}

type TaskRepository struct {
	db querier
}

func NewTaskRepository(db querier) *TaskRepository {
	return &TaskRepository{db: db}
}

// Create stores a task of an ACTIVE Project (ErrInvalidState otherwise). A
// child's parent must be an open, unexpired task of the same Project
// (ErrTaskNotOpen otherwise), and the child never outlives it: its expiry is
// capped at the parent's.
func (r *TaskRepository) Create(ctx context.Context, n NewTask) (Task, error) {
	t, err := scanTask(r.db.QueryRow(ctx,
		`WITH parent AS (
		   SELECT id, expire_time FROM tasks
		   WHERE id = NULLIF($2, '')::uuid AND project_id = $1 AND state = 'ACTIVE' AND expire_time > clock_timestamp()
		   FOR SHARE
		 )
		 INSERT INTO tasks (id, project_id, parent_task_id, description, created_by, client_id, expire_time, warn_time)
		 SELECT COALESCE(NULLIF($8, '')::uuid, gen_random_uuid()), p.id, parent.id, $3, $4, $5, capped.expire_time,
		   CASE WHEN capped.expire_time - clock_timestamp() > make_interval(secs => $7)
		     THEN capped.expire_time - make_interval(secs => $7) END
		 FROM projects p LEFT JOIN parent ON true
		 CROSS JOIN LATERAL (SELECT LEAST($6::timestamptz, parent.expire_time) AS expire_time) capped
		 WHERE p.id = $1 AND p.state = 'ACTIVE' AND ($2 = '' OR parent.id IS NOT NULL)
		 RETURNING `+taskColumns,
		n.ProjectID, n.ParentTaskID, n.Description, n.CreatedBy, n.ClientID, n.ExpireTime,
		TaskExpiryWarningLead.Seconds(), n.ID,
	))
	switch {
	case err == nil:
		return t, nil
	case n.ID != "" && isUniqueViolation(err):
		return Task{}, ErrTaskExists
	case errors.Is(err, pgx.ErrNoRows), isInvalidUUID(err):
		if n.ParentTaskID != "" {
			return Task{}, ErrTaskNotOpen
		}
		return Task{}, ErrInvalidState
	}
	return Task{}, fmt.Errorf("projectrepo: create task: %w", err)
}

// ErrTaskExists is returned by Create for an ID that already names a Task.
var ErrTaskExists = errors.New("projectrepo: task already exists")

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation
}

// Get returns the task id, or ErrNotFound.
func (r *TaskRepository) Get(ctx context.Context, id string) (Task, error) {
	t, err := scanTask(r.db.QueryRow(ctx, `SELECT `+taskColumns+` FROM tasks WHERE id = $1`, id))
	switch {
	case err == nil:
		return t, nil
	case errors.Is(err, pgx.ErrNoRows), isInvalidUUID(err):
		return Task{}, ErrNotFound
	}
	return Task{}, fmt.Errorf("projectrepo: get task: %w", err)
}

// ListByProject returns up to limit tasks of the Project, newest first,
// starting after the task afterID (empty for the first page).
func (r *TaskRepository) ListByProject(ctx context.Context, projectID, afterID string, limit int) ([]Task, error) {
	tasks, err := r.list(ctx,
		`WHERE project_id = $1 AND ($2 = '' OR (created_at, id) < (SELECT created_at, id FROM tasks WHERE id = NULLIF($2, '')::uuid))
		 ORDER BY created_at DESC, id DESC LIMIT $3`,
		projectID, afterID, limit)
	if isInvalidUUID(err) {
		return nil, ErrNotFound
	}
	return tasks, err
}

// Extend moves an open task's expiry later, to expire. It never moves it
// earlier, and arms the expiry warning for the new expiry; ErrTaskNotOpen when the task is closed, expired or already later.
func (r *TaskRepository) Extend(ctx context.Context, id string, expire time.Time) (Task, error) {
	t, err := scanTask(r.db.QueryRow(ctx,
		`UPDATE tasks SET expire_time = $2,
		   warn_time = CASE WHEN $2::timestamptz - clock_timestamp() > make_interval(secs => $3)
		     THEN $2::timestamptz - make_interval(secs => $3) END
		 WHERE id = $1 AND state = 'ACTIVE' AND expire_time > clock_timestamp() AND expire_time < $2
		 RETURNING `+taskColumns, id, expire, TaskExpiryWarningLead.Seconds()))
	switch {
	case err == nil:
		return t, nil
	case errors.Is(err, pgx.ErrNoRows):
		return Task{}, ErrTaskNotOpen
	}
	return Task{}, fmt.Errorf("projectrepo: extend task: %w", err)
}

// BeginClose moves the task and every task below it that is not CLOSED to
// CLOSING, clearing any cleanup backoff so that the next sweep tries at once.
func (r *TaskRepository) BeginClose(ctx context.Context, id string) error {
	_, err := r.db.Exec(ctx,
		`WITH RECURSIVE tree AS (
		   SELECT id FROM tasks WHERE id = $1
		   UNION ALL
		   SELECT c.id FROM tasks c JOIN tree ON c.parent_task_id = tree.id
		 )
		 UPDATE tasks SET state = 'CLOSING', cleanup_attempts = 0, cleanup_next_at = NULL,
		   cleanup_blocked = FALSE, cleanup_message = ''
		 WHERE id IN (SELECT id FROM tree) AND state <> 'CLOSED'`, id)
	if err != nil {
		return fmt.Errorf("projectrepo: close task: %w", err)
	}
	return nil
}

// CloseOrphans moves open tasks whose parent is no longer open to CLOSING: a
// child created while its parent was being closed.
func (r *TaskRepository) CloseOrphans(ctx context.Context) error {
	_, err := r.db.Exec(ctx,
		`UPDATE tasks c SET state = 'CLOSING' FROM tasks p
		 WHERE c.parent_task_id = p.id AND p.state <> 'ACTIVE' AND c.state = 'ACTIVE'`)
	if err != nil {
		return fmt.Errorf("projectrepo: close orphaned tasks: %w", err)
	}
	return nil
}

// sweepable restricts the sweeper to ACTIVE Projects: a Project pending deletion
// can still be restored, and its deletion cleans up on its own.
const sweepable = `EXISTS (SELECT 1 FROM projects p WHERE p.id = tasks.project_id AND p.state = 'ACTIVE')`

// ListExpired returns the open tasks whose expiry is at or before now.
func (r *TaskRepository) ListExpired(ctx context.Context, now time.Time) ([]Task, error) {
	return r.list(ctx, `WHERE state = 'ACTIVE' AND expire_time <= $1 AND `+sweepable+` ORDER BY expire_time, id`, now)
}

// ListActiveWithClient returns the open tasks created through an OAuth client,
// for the sweeper to find those of a removed agent (ADR-0169).
func (r *TaskRepository) ListActiveWithClient(ctx context.Context) ([]Task, error) {
	return r.list(ctx, `WHERE state = 'ACTIVE' AND client_id <> '' AND `+sweepable+` ORDER BY created_at, id`)
}

// ClaimExpiryWarnings returns the open, unexpired tasks whose warning is due at
// now and marks each as warned, in one statement: no task is returned twice.
func (r *TaskRepository) ClaimExpiryWarnings(ctx context.Context, now time.Time) ([]Task, error) {
	rows, err := r.db.Query(ctx,
		`UPDATE tasks SET warn_time = NULL
		 WHERE state = 'ACTIVE' AND warn_time <= $1 AND expire_time > $1 AND `+sweepable+`
		 RETURNING `+taskColumns, now)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: claim task expiry warnings: %w", err)
	}
	return scanTasks(rows)
}

// ListClosable returns the CLOSING tasks that are due for a cleanup attempt at
// now.
func (r *TaskRepository) ListClosable(ctx context.Context, now time.Time) ([]Task, error) {
	return r.list(ctx,
		`WHERE state = 'CLOSING' AND (cleanup_next_at IS NULL OR cleanup_next_at <= $1)
		   AND `+sweepable+` ORDER BY expire_time, id`, now)
}

// RecordCleanupFailure keeps a CLOSING task's last failure and its next attempt.
func (r *TaskRepository) RecordCleanupFailure(ctx context.Context, id, message string, blocked bool, nextAt time.Time) error {
	_, err := r.db.Exec(ctx,
		`UPDATE tasks SET cleanup_message = $2, cleanup_blocked = $3, cleanup_attempts = cleanup_attempts + 1, cleanup_next_at = $4
		 WHERE id = $1 AND state = 'CLOSING'`, id, message, blocked, nextAt)
	if err != nil {
		return fmt.Errorf("projectrepo: record task cleanup failure: %w", err)
	}
	return nil
}

// MarkClosed finishes a CLOSING task that owns no Environment any more and has
// no child still open or closing. ErrInvalidState otherwise.
func (r *TaskRepository) MarkClosed(ctx context.Context, id string) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE tasks SET state = 'CLOSED', close_time = clock_timestamp(), cleanup_message = '', cleanup_blocked = false
		 WHERE id = $1 AND state = 'CLOSING' AND NOT EXISTS (SELECT 1 FROM environments e WHERE e.task_id = tasks.id)
		   AND NOT EXISTS (SELECT 1 FROM tasks c WHERE c.parent_task_id = tasks.id AND c.state <> 'CLOSED')`, id)
	if err != nil {
		return fmt.Errorf("projectrepo: mark task closed: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrInvalidState
	}
	return nil
}

// PurgeClosed removes the tasks closed before closedBefore. A task with a child
// row stays until a later pass, so that the parent_task_id cascade never
// removes a task that was not itself due.
func (r *TaskRepository) PurgeClosed(ctx context.Context, closedBefore time.Time) error {
	_, err := r.db.Exec(ctx,
		`DELETE FROM tasks p
		 WHERE p.state = 'CLOSED' AND p.close_time < $1
		   AND NOT EXISTS (SELECT 1 FROM tasks c WHERE c.parent_task_id = p.id)`, closedBefore)
	if err != nil {
		return fmt.Errorf("projectrepo: purge closed tasks: %w", err)
	}
	return nil
}

// list runs SELECT taskColumns FROM tasks <clause> (a trusted, constant tail).
func (r *TaskRepository) list(ctx context.Context, clause string, args ...any) ([]Task, error) {
	rows, err := r.db.Query(ctx, `SELECT `+taskColumns+` FROM tasks `+clause, args...)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: list tasks: %w", err)
	}
	return scanTasks(rows)
}

func scanTasks(rows pgx.Rows) ([]Task, error) {
	defer rows.Close()
	var result []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("projectrepo: scan task: %w", err)
		}
		result = append(result, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("projectrepo: read tasks: %w", err)
	}
	return result, nil
}
