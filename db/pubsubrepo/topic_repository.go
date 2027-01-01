package pubsubrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/pkg/managedlabel"
)

const topicColumns = `id, project_id, name, retention_seconds, max_bytes, max_msg_bytes,
	state, failure_reason, failure_count, next_attempt_at, created_at, updated_at, labels, deleted_at, task_id`

// Topic mirrors one row of pubsub_topics (pubsub-service-design.md 3).
type Topic struct {
	ID               string
	ProjectID        string
	Name             string
	RetentionSeconds int64
	MaxBytes         int64
	MaxMsgBytes      int64
	State            string
	FailureReason    string
	FailureCount     int
	NextAttemptAt    time.Time
	CreatedAt        time.Time
	// UpdatedAt changes only on Update, never on the convergence loop's writes;
	// it is the source of the API etag.
	UpdatedAt time.Time
	// Labels holds the reserved paas.dev/managed-by label (ADR-0130 decision 16);
	// never nil after a read.
	Labels    map[string]string
	DeletedAt *time.Time
	// TaskID is the Task that owns the Topic (ADR-0157), "" if none.
	TaskID string
}

// NewTopic is the input of Create. The limits must already be resolved to
// concrete positive values (platform defaults applied by the caller).
type NewTopic struct {
	ProjectID        string
	Name             string
	RetentionSeconds int64
	MaxBytes         int64
	MaxMsgBytes      int64
	Labels           map[string]string
	// MaxTotalBytes caps the sum of max_bytes over the Project's non-DELETED
	// Topics, this one included. 0 means no cap.
	MaxTotalBytes int64
	TaskID        string
}

// TopicUpdate is what Update stores: the limits already resolved to concrete
// positive values, and the whole label set.
type TopicUpdate struct {
	RetentionSeconds int64
	MaxBytes         int64
	MaxMsgBytes      int64
	Labels           map[string]string
	// MaxTotalBytes is NewTopic.MaxTotalBytes. Set it only when MaxBytes grows,
	// so that a Project already over a lowered cap can still change its Topics.
	MaxTotalBytes int64
}

// TopicRepository persists Topics.
type TopicRepository struct {
	pool *pgxpool.Pool
}

// NewTopicRepository returns a TopicRepository backed by pool.
func NewTopicRepository(pool *pgxpool.Pool) *TopicRepository {
	return &TopicRepository{pool: pool}
}

// Create inserts a PENDING Topic. It returns ErrNameTaken when a live Topic of
// the Project already uses the name, and ErrStorageExceeded when the Topic
// would take the Project's total over n.MaxTotalBytes.
func (r *TopicRepository) Create(ctx context.Context, n NewTopic) (Topic, error) {
	var t Topic
	err := r.withinTotal(ctx, n.ProjectID, n.MaxTotalBytes, func(q querier) (err error) {
		t, err = scanTopic(q.QueryRow(ctx,
			`INSERT INTO pubsub_topics (project_id, name, retention_seconds, max_bytes, max_msg_bytes, labels, task_id)
			 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING `+topicColumns,
			n.ProjectID, n.Name, n.RetentionSeconds, n.MaxBytes, n.MaxMsgBytes, managedlabel.OrEmpty(n.Labels), n.TaskID))
		return err
	})
	switch {
	case isUniqueViolation(err):
		return Topic{}, ErrNameTaken
	case errors.Is(err, ErrStorageExceeded):
		return Topic{}, err
	case err != nil:
		return Topic{}, fmt.Errorf("pubsubrepo: create topic: %w", err)
	}
	return t, nil
}

// querier is what a pool and a transaction share.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// withinTotal runs write, and with maxTotal above 0 keeps it only if the sum of
// max_bytes over the Project's non-DELETED Topics is then at most maxTotal. A
// per-Project advisory lock makes concurrent writers, on any replica, see each
// other's rows.
func (r *TopicRepository) withinTotal(ctx context.Context, projectID string, maxTotal int64, write func(querier) error) error {
	if maxTotal <= 0 {
		return write(r.pool)
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('pubsub_topics:' || $1, 0))`, projectID); err != nil {
		return fmt.Errorf("lock the project's topics: %w", err)
	}
	if err := write(tx); err != nil {
		return err
	}
	var total int64
	// Capped so that the sum, a numeric in Postgres, always fits.
	if err := tx.QueryRow(ctx,
		`SELECT least(coalesce(sum(max_bytes), 0), 9223372036854775807)::bigint FROM pubsub_topics
		 WHERE project_id = $1 AND state <> 'DELETED'`, projectID).Scan(&total); err != nil {
		return fmt.Errorf("sum the project's topics: %w", err)
	}
	if total > maxTotal {
		return fmt.Errorf("%w: the topics would reserve %d of %d bytes", ErrStorageExceeded, total, maxTotal)
	}
	return tx.Commit(ctx)
}

// Get returns the live Topic of the Project, or ErrNotFound.
func (r *TopicRepository) Get(ctx context.Context, projectID, id string) (Topic, error) {
	t, err := scanTopic(r.pool.QueryRow(ctx,
		`SELECT `+topicColumns+` FROM pubsub_topics
		 WHERE project_id = $1 AND id = $2 AND state <> 'DELETED'`, projectID, id))
	if err != nil {
		return Topic{}, notFoundOr(err, "get topic")
	}
	return t, nil
}

// List returns up to pageSize live Topics of the Project ordered by id, after
// pageToken (the previous page's last id), optionally only the one called name.
// nextPageToken is empty on the last page.
func (r *TopicRepository) List(ctx context.Context, projectID, name string, pageSize int, pageToken string) (topics []Topic, next string, err error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+topicColumns+` FROM pubsub_topics
		 WHERE project_id = $1 AND state <> 'DELETED'
		   AND ($2 = '' OR name = $2)
		   AND ($3 = '' OR id > $3::uuid)
		 ORDER BY id LIMIT $4`, projectID, name, pageToken, pageSize)
	if err != nil {
		return nil, "", fmt.Errorf("pubsubrepo: list topics: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		t, err := scanTopic(rows)
		if err != nil {
			return nil, "", fmt.Errorf("pubsubrepo: scan topic: %w", err)
		}
		topics = append(topics, t)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("pubsubrepo: list topics: %w", err)
	}
	return topics, nextPageToken(pageSize, len(topics), func() string { return topics[len(topics)-1].ID }), nil
}

// Update stores limits and labels on the PENDING or ACTIVE Topic and schedules it for
// reconvergence, but only if its updated_at is still ifUpdatedAt (the value the
// caller read), so the etag check and the write are one statement. It returns
// ErrNotFound for an unknown or DELETED Topic, ErrNotActive for one being
// deleted, ErrStale when the Topic changed since it was read, and
// ErrStorageExceeded when u.MaxTotalBytes would be passed.
func (r *TopicRepository) Update(ctx context.Context, projectID, id string, ifUpdatedAt time.Time, u TopicUpdate) (Topic, error) {
	var t Topic
	err := r.withinTotal(ctx, projectID, u.MaxTotalBytes, func(q querier) (err error) {
		t, err = scanTopic(q.QueryRow(ctx,
			`UPDATE pubsub_topics
			   SET retention_seconds = $4, max_bytes = $5, max_msg_bytes = $6, labels = $7,
			       updated_at = clock_timestamp(), next_attempt_at = now()
			 WHERE project_id = $1 AND id = $2 AND updated_at = $3 AND state IN ('PENDING', 'ACTIVE')
			 RETURNING `+topicColumns,
			projectID, id, ifUpdatedAt, u.RetentionSeconds, u.MaxBytes, u.MaxMsgBytes, managedlabel.OrEmpty(u.Labels)))
		return err
	})
	switch {
	case err == nil:
		return t, nil
	case errors.Is(err, ErrStorageExceeded):
		return Topic{}, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Topic{}, fmt.Errorf("pubsubrepo: update topic: %w", err)
	}
	current, err := r.Get(ctx, projectID, id)
	switch {
	case err != nil:
		return Topic{}, err
	case current.State == stateDeleting:
		return Topic{}, ErrNotActive
	default:
		return Topic{}, ErrStale
	}
}

// CountLive returns the Project's non-DELETED Topics, the figure the quota is
// checked against.
func (r *TopicRepository) CountLive(ctx context.Context, projectID string) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM pubsub_topics WHERE project_id = $1 AND state <> 'DELETED'`, projectID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("pubsubrepo: count topics: %w", err)
	}
	return n, nil
}

// MarkDeleting moves the Topic and all its Subscriptions to DELETING in one
// transaction, so the convergence loop removes the Stream and every Consumer.
// It is idempotent for a Topic that is already DELETING and returns
// ErrNotFound for an unknown or DELETED one.
func (r *TopicRepository) MarkDeleting(ctx context.Context, projectID, id string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pubsubrepo: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var state string
	err = tx.QueryRow(ctx,
		`SELECT state FROM pubsub_topics
		 WHERE project_id = $1 AND id = $2 AND state <> 'DELETED' FOR UPDATE`, projectID, id).Scan(&state)
	if err != nil {
		return notFoundOr(err, "lock topic")
	}
	if state != stateDeleting {
		if err := markTopicDeleting(ctx, tx, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pubsubrepo: commit: %w", err)
	}
	return nil
}

// TransitionState moves the Topic from one state to another and reports
// whether it was in the from state. Moving to DELETED stamps deleted_at.
func (r *TopicRepository) TransitionState(ctx context.Context, id, from, to string) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE pubsub_topics SET state = $3, failure_reason = '', next_attempt_at = now(),
		   deleted_at = CASE WHEN $3 = 'DELETED' THEN now() ELSE deleted_at END
		 WHERE id = $1 AND state = $2`, id, from, to)
	if err != nil {
		return false, fmt.Errorf("pubsubrepo: transition topic: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// LeaseDue returns up to limit Topics whose convergence is due (PENDING,
// DELETING, or ACTIVE and due for re-verification) and leases them for lease.
func (r *TopicRepository) LeaseDue(ctx context.Context, limit int, lease time.Duration) ([]Topic, error) {
	return leaseDue(ctx, r.pool, "pubsub_topics", topicColumns, limit, lease, scanTopic)
}

// Converged records that the Topic's Stream matches the row; see converged.
func (r *TopicRepository) Converged(ctx context.Context, id, observed string, resync time.Duration) (bool, error) {
	return converged(ctx, r.pool, "pubsub_topics", id, observed, resync)
}

// RecordFailure stores why the Topic could not be converged and backs off.
func (r *TopicRepository) RecordFailure(ctx context.Context, id, reason string) error {
	return recordFailure(ctx, r.pool, "pubsub_topics", "id", id, reason)
}

func scanTopic(row pgx.Row) (Topic, error) {
	var t Topic
	err := row.Scan(&t.ID, &t.ProjectID, &t.Name, &t.RetentionSeconds, &t.MaxBytes, &t.MaxMsgBytes,
		&t.State, &t.FailureReason, &t.FailureCount, &t.NextAttemptAt, &t.CreatedAt, &t.UpdatedAt, &t.Labels, &t.DeletedAt, &t.TaskID)
	return t, err
}

// CountByState returns the non-DELETED Topics per state, for the state gauge.
func (r *TopicRepository) CountByState(ctx context.Context) (map[string]int, error) {
	return countByState(ctx, r.pool, "pubsub_topics")
}

// markTopicDeleting moves a locked Topic and its Subscriptions to DELETING.
func markTopicDeleting(ctx context.Context, tx pgx.Tx, id string) error {
	if _, err := tx.Exec(ctx,
		`UPDATE pubsub_topics SET state = 'DELETING', next_attempt_at = now(), deleted_at = now()
		 WHERE id = $1`, id); err != nil {
		return fmt.Errorf("pubsubrepo: mark topic deleting: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`UPDATE pubsub_subscriptions SET state = 'DELETING', next_attempt_at = now(), deleted_at = now()
		 WHERE topic_id = $1 AND state IN ('PENDING', 'ACTIVE')`, id); err != nil {
		return fmt.Errorf("pubsubrepo: mark subscriptions deleting: %w", err)
	}
	return nil
}
