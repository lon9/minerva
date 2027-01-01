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

const subscriptionColumns = `id, project_id, topic_id, name, ack_wait_seconds, max_deliver,
	start_from, state, failure_reason, failure_count, next_attempt_at, created_at, updated_at, labels, deleted_at, task_id`

// Subscription mirrors one row of pubsub_subscriptions. StartFrom is "ALL" or
// "NEW".
type Subscription struct {
	ID             string
	ProjectID      string
	TopicID        string
	Name           string
	AckWaitSeconds int64
	MaxDeliver     int32
	StartFrom      string
	State          string
	FailureReason  string
	FailureCount   int
	NextAttemptAt  time.Time
	CreatedAt      time.Time
	// UpdatedAt changes only on Update; it is the source of the API etag.
	UpdatedAt time.Time
	// Labels holds the reserved paas.dev/managed-by label (ADR-0130 decision 16);
	// never nil after a read.
	Labels    map[string]string
	DeletedAt *time.Time
	// TaskID is the Task that owns the Subscription (ADR-0157), "" if none.
	TaskID string
}

// NewSubscription is the input of Create. The limits must already be resolved
// to concrete positive values.
type NewSubscription struct {
	ProjectID      string
	TopicID        string
	Name           string
	AckWaitSeconds int64
	MaxDeliver     int32
	StartFrom      string
	Labels         map[string]string
	TaskID         string
}

// SubscriptionUpdate is what Update stores: the limits already resolved to
// concrete positive values, and the whole label set.
type SubscriptionUpdate struct {
	AckWaitSeconds int64
	MaxDeliver     int32
	Labels         map[string]string
}

// SubscriptionRepository persists Subscriptions.
type SubscriptionRepository struct {
	pool *pgxpool.Pool
}

// NewSubscriptionRepository returns a SubscriptionRepository backed by pool.
func NewSubscriptionRepository(pool *pgxpool.Pool) *SubscriptionRepository {
	return &SubscriptionRepository{pool: pool}
}

// Create inserts a PENDING Subscription on an ACTIVE Topic of the Project. It
// returns ErrNotFound when the Topic is unknown (or belongs to another
// Project), ErrTopicNotActive when it is not ACTIVE, and ErrNameTaken when the
// Topic already has a live Subscription of that name. The Topic row is locked
// FOR SHARE so a concurrent Topic deletion cannot slip in between the check and
// the insert.
func (r *SubscriptionRepository) Create(ctx context.Context, n NewSubscription) (Subscription, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Subscription{}, fmt.Errorf("pubsubrepo: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var topicState string
	err = tx.QueryRow(ctx,
		`SELECT state FROM pubsub_topics
		 WHERE project_id = $1 AND id = $2 AND state <> 'DELETED' FOR SHARE`, n.ProjectID, n.TopicID).Scan(&topicState)
	if err != nil {
		return Subscription{}, notFoundOr(err, "lock topic")
	}
	if topicState != stateActive {
		return Subscription{}, ErrTopicNotActive
	}

	s, err := scanSubscription(tx.QueryRow(ctx,
		`INSERT INTO pubsub_subscriptions (project_id, topic_id, name, ack_wait_seconds, max_deliver, start_from, labels, task_id)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+subscriptionColumns,
		n.ProjectID, n.TopicID, n.Name, n.AckWaitSeconds, n.MaxDeliver, n.StartFrom, managedlabel.OrEmpty(n.Labels), n.TaskID))
	if isUniqueViolation(err) {
		return Subscription{}, ErrNameTaken
	}
	if err != nil {
		return Subscription{}, fmt.Errorf("pubsubrepo: create subscription: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Subscription{}, fmt.Errorf("pubsubrepo: commit: %w", err)
	}
	return s, nil
}

// Get returns the live Subscription of the Project, or ErrNotFound.
func (r *SubscriptionRepository) Get(ctx context.Context, projectID, id string) (Subscription, error) {
	s, err := scanSubscription(r.pool.QueryRow(ctx,
		`SELECT `+subscriptionColumns+` FROM pubsub_subscriptions
		 WHERE project_id = $1 AND id = $2 AND state <> 'DELETED'`, projectID, id))
	if err != nil {
		return Subscription{}, notFoundOr(err, "get subscription")
	}
	return s, nil
}

// List returns up to pageSize live Subscriptions of the Project ordered by id,
// after pageToken, optionally only those of topicID and only the one called name.
func (r *SubscriptionRepository) List(ctx context.Context, projectID, topicID, name string, pageSize int, pageToken string) (subs []Subscription, next string, err error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+subscriptionColumns+` FROM pubsub_subscriptions
		 WHERE project_id = $1 AND state <> 'DELETED'
		   AND ($2 = '' OR topic_id = $2::uuid)
		   AND ($3 = '' OR name = $3)
		   AND ($4 = '' OR id > $4::uuid)
		 ORDER BY id LIMIT $5`, projectID, topicID, name, pageToken, pageSize)
	if err != nil {
		return nil, "", fmt.Errorf("pubsubrepo: list subscriptions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		s, err := scanSubscription(rows)
		if err != nil {
			return nil, "", fmt.Errorf("pubsubrepo: scan subscription: %w", err)
		}
		subs = append(subs, s)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("pubsubrepo: list subscriptions: %w", err)
	}
	return subs, nextPageToken(pageSize, len(subs), func() string { return subs[len(subs)-1].ID }), nil
}

// Update stores limits on the PENDING or ACTIVE Subscription and schedules it
// for reconvergence, but only if its updated_at is still ifUpdatedAt. Errors
// are as for TopicRepository.Update.
func (r *SubscriptionRepository) Update(ctx context.Context, projectID, id string, ifUpdatedAt time.Time, u SubscriptionUpdate) (Subscription, error) {
	s, err := scanSubscription(r.pool.QueryRow(ctx,
		`UPDATE pubsub_subscriptions
		   SET ack_wait_seconds = $4, max_deliver = $5, labels = $6,
		       updated_at = clock_timestamp(), next_attempt_at = now()
		 WHERE project_id = $1 AND id = $2 AND updated_at = $3 AND state IN ('PENDING', 'ACTIVE')
		 RETURNING `+subscriptionColumns,
		projectID, id, ifUpdatedAt, u.AckWaitSeconds, u.MaxDeliver, managedlabel.OrEmpty(u.Labels)))
	if err == nil {
		return s, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Subscription{}, fmt.Errorf("pubsubrepo: update subscription: %w", err)
	}
	current, err := r.Get(ctx, projectID, id)
	switch {
	case err != nil:
		return Subscription{}, err
	case current.State == stateDeleting:
		return Subscription{}, ErrNotActive
	default:
		return Subscription{}, ErrStale
	}
}

// CountLive returns the Project's non-DELETED Subscriptions, the figure the
// quota is checked against.
func (r *SubscriptionRepository) CountLive(ctx context.Context, projectID string) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM pubsub_subscriptions WHERE project_id = $1 AND state <> 'DELETED'`, projectID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("pubsubrepo: count subscriptions: %w", err)
	}
	return n, nil
}

// MarkDeleting moves one Subscription to DELETING. It is idempotent for a
// Subscription that is already DELETING and returns ErrNotFound for an unknown
// or DELETED one.
func (r *SubscriptionRepository) MarkDeleting(ctx context.Context, projectID, id string) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE pubsub_subscriptions SET state = 'DELETING', next_attempt_at = now(), deleted_at = now()
		 WHERE project_id = $1 AND id = $2 AND state IN ('PENDING', 'ACTIVE')`, projectID, id)
	if err != nil {
		return fmt.Errorf("pubsubrepo: mark subscription deleting: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	_, err = r.Get(ctx, projectID, id)
	return err
}

// TransitionState moves the Subscription from one state to another and reports
// whether it was in the from state. Moving to DELETED stamps deleted_at.
func (r *SubscriptionRepository) TransitionState(ctx context.Context, id, from, to string) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE pubsub_subscriptions SET state = $3, failure_reason = '', next_attempt_at = now(),
		   deleted_at = CASE WHEN $3 = 'DELETED' THEN now() ELSE deleted_at END
		 WHERE id = $1 AND state = $2`, id, from, to)
	if err != nil {
		return false, fmt.Errorf("pubsubrepo: transition subscription: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// LeaseDue returns up to limit Subscriptions whose convergence is due and
// leases them for lease.
func (r *SubscriptionRepository) LeaseDue(ctx context.Context, limit int, lease time.Duration) ([]Subscription, error) {
	return leaseDue(ctx, r.pool, "pubsub_subscriptions", subscriptionColumns, limit, lease, scanSubscription)
}

// Converged records that the Subscription's Consumer matches the row; see converged.
func (r *SubscriptionRepository) Converged(ctx context.Context, id, observed string, resync time.Duration) (bool, error) {
	return converged(ctx, r.pool, "pubsub_subscriptions", id, observed, resync)
}

// RecordFailure stores why the Subscription could not be converged and backs off.
func (r *SubscriptionRepository) RecordFailure(ctx context.Context, id, reason string) error {
	return recordFailure(ctx, r.pool, "pubsub_subscriptions", "id", id, reason)
}

func scanSubscription(row pgx.Row) (Subscription, error) {
	var s Subscription
	err := row.Scan(&s.ID, &s.ProjectID, &s.TopicID, &s.Name, &s.AckWaitSeconds, &s.MaxDeliver,
		&s.StartFrom, &s.State, &s.FailureReason, &s.FailureCount, &s.NextAttemptAt, &s.CreatedAt, &s.UpdatedAt, &s.Labels, &s.DeletedAt, &s.TaskID)
	return s, err
}

// CountByState returns the non-DELETED Subscriptions per state, for the state
// gauge.
func (r *SubscriptionRepository) CountByState(ctx context.Context) (map[string]int, error) {
	return countByState(ctx, r.pool, "pubsub_subscriptions")
}
