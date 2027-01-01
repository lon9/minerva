package pubsub

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/pubsubrepo"
)

// purgePageSize is how many Topics PurgeProject marks per List call.
const purgePageSize = 100

// PurgeProject removes everything a deleted Project owns (ProjectPurger).
// It is idempotent and meant to be polled (ADR-0074/0075): each call moves the
// teardown one step forward and returns how many Topics and Subscriptions are
// still being removed by the Converger. Only when none remain is the NATS
// Account itself deleted, so its Streams are never orphaned.
func (s *Service) PurgeProject(ctx context.Context, projectID string) (int, error) {
	if err := s.markTopicsDeleting(ctx, projectID); err != nil {
		return 0, err
	}
	topics, err := s.cfg.Topics.CountLive(ctx, projectID)
	if err != nil {
		return 0, fmt.Errorf("pubsub: count topics: %w", err)
	}
	subs, err := s.cfg.Subscriptions.CountLive(ctx, projectID)
	if err != nil {
		return 0, fmt.Errorf("pubsub: count subscriptions: %w", err)
	}
	if remaining := topics + subs; remaining > 0 {
		return remaining, nil
	}
	return 0, s.teardownAccount(ctx, projectID)
}

// markTopicsDeleting moves every live Topic (and through it, its Subscriptions)
// to DELETING.
func (s *Service) markTopicsDeleting(ctx context.Context, projectID string) error {
	token := ""
	for {
		topics, next, err := s.cfg.Topics.List(ctx, projectID, "", purgePageSize, token)
		if err != nil {
			return fmt.Errorf("pubsub: list topics: %w", err)
		}
		for _, t := range topics {
			if err := s.cfg.Topics.MarkDeleting(ctx, projectID, t.ID); err != nil && !errors.Is(err, pubsubrepo.ErrNotFound) {
				return fmt.Errorf("pubsub: mark topic %s deleting: %w", t.ID, err)
			}
		}
		if next == "" {
			return nil
		}
		token = next
	}
}

// teardownAccount deletes the Project's NATS Account. The row is parked as
// DELETING first so the Converger stops pushing its JWT; the signing key is
// deleted only after the cluster has dropped the Account, so a failed attempt
// can be retried with everything still in place.
func (s *Service) teardownAccount(ctx context.Context, projectID string) error {
	a, err := s.cfg.Accounts.Get(ctx, projectID)
	if errors.Is(err, pubsubrepo.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("pubsub: get account: %w", err)
	}
	if err := s.cfg.Accounts.MarkDeleting(ctx, projectID); err != nil {
		return fmt.Errorf("pubsub: mark account deleting: %w", err)
	}
	if err := s.cfg.Backend.DeleteAccount(ctx, a.AccountPublicKey); err != nil {
		return fmt.Errorf("pubsub: delete account from nats: %w", err)
	}
	if err := s.cfg.Signer.DeleteSigningKey(ctx, a.SigningKeyRef); err != nil {
		return fmt.Errorf("pubsub: delete signing key: %w", err)
	}
	if err := s.cfg.Accounts.MarkDeleted(ctx, projectID); err != nil {
		return fmt.Errorf("pubsub: mark account deleted: %w", err)
	}
	return nil
}
