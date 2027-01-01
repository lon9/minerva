package pubsub

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/svcoperator"
)

// PurgeTask marks the Subscriptions and then the Topics taskID owns for
// deletion and returns how many are still there (ADR-0157). A Topic something
// else subscribes to is kept and reported.
func (s *Service) PurgeTask(ctx context.Context, projectID, taskID string) (int, error) {
	subs, err := s.cfg.Subscriptions.ListByTask(ctx, projectID, taskID)
	if err != nil {
		return 0, fmt.Errorf("pubsub: list task subscriptions: %w", err)
	}
	for _, sub := range subs {
		if err := s.cfg.Subscriptions.MarkDeleting(ctx, projectID, sub.ID); err != nil && !errors.Is(err, pubsubrepo.ErrNotFound) {
			return 0, fmt.Errorf("pubsub: delete subscription %s: %w", sub.ID, err)
		}
	}
	topics, err := s.cfg.Topics.ListByTask(ctx, projectID, taskID)
	if err != nil {
		return 0, fmt.Errorf("pubsub: list task topics: %w", err)
	}
	var refusal error
	for _, topic := range topics {
		err := s.cfg.Topics.MarkTaskDeleting(ctx, projectID, topic.ID, taskID)
		switch {
		case errors.Is(err, pubsubrepo.ErrForeignSubscription):
			refusal = &svcoperator.TaskRefusal{Reason: fmt.Sprintf("topic %q has a subscription that does not belong to the task: delete the subscription, and the topic is deleted", topic.Name)}
		case err != nil && !errors.Is(err, pubsubrepo.ErrNotFound):
			return 0, fmt.Errorf("pubsub: delete topic %s: %w", topic.ID, err)
		}
	}
	if refusal != nil {
		return 0, refusal
	}
	return len(subs) + len(topics), nil
}
