package pubsubrepo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ErrForeignSubscription keeps a Task's Topic that something else subscribes to.
var ErrForeignSubscription = errors.New("pubsubrepo: the topic has a subscription of another owner")

// ListByTask returns the live Topics taskID owns in the Project.
func (r *TopicRepository) ListByTask(ctx context.Context, projectID, taskID string) ([]Topic, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+topicColumns+` FROM pubsub_topics
		 WHERE project_id = $1 AND task_id = $2 AND task_id <> '' AND state <> 'DELETED' ORDER BY id`, projectID, taskID)
	if err != nil {
		return nil, fmt.Errorf("pubsubrepo: list task topics: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Topic, error) { return scanTopic(row) })
}

// MarkTaskDeleting is MarkDeleting for the Task that owns the Topic. It refuses
// with ErrForeignSubscription rather than delete, with the Topic, a
// Subscription the Task does not own. The Topic row lock keeps one from being
// created in between.
func (r *TopicRepository) MarkTaskDeleting(ctx context.Context, projectID, id, taskID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pubsubrepo: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var state string
	err = tx.QueryRow(ctx,
		`SELECT state FROM pubsub_topics
		 WHERE project_id = $1 AND id = $2 AND task_id = $3 AND task_id <> '' AND state <> 'DELETED' FOR UPDATE`, projectID, id, taskID).Scan(&state)
	if err != nil {
		return notFoundOr(err, "lock topic")
	}
	if state == stateDeleting {
		return nil
	}
	var foreign bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM pubsub_subscriptions
		 WHERE topic_id = $1 AND state IN ('PENDING', 'ACTIVE') AND task_id <> $2)`, id, taskID).Scan(&foreign); err != nil {
		return fmt.Errorf("pubsubrepo: check subscriptions: %w", err)
	}
	if foreign {
		return ErrForeignSubscription
	}
	if err := markTopicDeleting(ctx, tx, id); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pubsubrepo: commit: %w", err)
	}
	return nil
}

// ListByTask returns the live Subscriptions taskID owns in the Project.
func (r *SubscriptionRepository) ListByTask(ctx context.Context, projectID, taskID string) ([]Subscription, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+subscriptionColumns+` FROM pubsub_subscriptions
		 WHERE project_id = $1 AND task_id = $2 AND task_id <> '' AND state <> 'DELETED' ORDER BY id`, projectID, taskID)
	if err != nil {
		return nil, fmt.Errorf("pubsubrepo: list task subscriptions: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Subscription, error) { return scanSubscription(row) })
}
