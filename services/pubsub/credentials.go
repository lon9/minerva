package pubsub

import (
	"context"
	"errors"
	"fmt"

	"github.com/nats-io/nkeys"

	"github.com/lon9/minerva/pkg/natsaccount"
)

const (
	roleNamePublisher  = "PUBLISHER"
	roleNameSubscriber = "SUBSCRIBER"
)

// IssueCredentials signs a short-lived user JWT bound to the caller's NKey,
// limited to one Topic (PUBLISHER) or one Subscription (SUBSCRIBER). The target
// must belong to the Project and be ACTIVE (pubsub-service-design.md 5.2).
func (s *Service) IssueCredentials(ctx context.Context, in IssueInput) (Credentials, error) {
	role, err := validateIssueTarget(in)
	if err != nil {
		return Credentials{}, err
	}
	topicName, subscriptionName, err := s.resolveTarget(ctx, in)
	if err != nil {
		return Credentials{}, err
	}
	acct, err := s.cfg.Accounts.Get(ctx, in.ProjectID)
	if err != nil {
		return Credentials{}, mapRepoError(err)
	}
	if acct.SuspendedAt != nil {
		return Credentials{}, ErrSuspended
	}
	cred, err := natsaccount.IssueUserJWT(ctx, s.cfg.Signer, natsaccount.UserRequest{
		AccountPublicKey: acct.AccountPublicKey,
		SigningKeyRef:    acct.SigningKeyRef,
		UserPublicKey:    in.UserPublicKey,
		Role:             role,
		Topic:            topicName,
		Subscription:     subscriptionName,
		TTL:              in.TTL,
	}, s.cfg.Now())
	if errors.Is(err, natsaccount.ErrInvalidUserKey) || errors.Is(err, natsaccount.ErrInvalidTTL) || errors.Is(err, natsaccount.ErrInvalidRole) {
		return Credentials{}, fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	if err != nil {
		return Credentials{}, fmt.Errorf("pubsub: issue user jwt: %w", err)
	}
	return Credentials{JWT: cred.JWT, ServerURL: s.cfg.ServerURL, ExpiresAt: cred.ExpiresAt}, nil
}

// validateIssueTarget checks the role/target pairing before any lookup, so a
// malformed request never reveals whether an id exists.
func validateIssueTarget(in IssueInput) (natsaccount.Role, error) {
	switch {
	case in.Role == roleNamePublisher && in.TopicID != "" && in.SubscriptionID == "":
		return natsaccount.RolePublisher, nil
	case in.Role == roleNameSubscriber && in.SubscriptionID != "" && in.TopicID == "":
		return natsaccount.RoleSubscriber, nil
	default:
		return "", fmt.Errorf("%w: a PUBLISHER needs exactly a topic_id and a SUBSCRIBER exactly a subscription_id", ErrInvalidArgument)
	}
}

// resolveTarget returns the Topic name and, for a subscriber, the
// Subscription name, after checking the target is the Project's and ACTIVE.
func (s *Service) resolveTarget(ctx context.Context, in IssueInput) (topicName, subscriptionName string, err error) {
	if in.Role == roleNamePublisher {
		t, err := s.cfg.Topics.Get(ctx, in.ProjectID, in.TopicID)
		if err != nil {
			return "", "", mapRepoError(err)
		}
		if t.State != stateActive {
			return "", "", fmt.Errorf("%w: topic is %s", ErrNotActive, t.State)
		}
		return t.Name, "", nil
	}
	sub, err := s.cfg.Subscriptions.Get(ctx, in.ProjectID, in.SubscriptionID)
	if err != nil {
		return "", "", mapRepoError(err)
	}
	if sub.State != stateActive {
		return "", "", fmt.Errorf("%w: subscription is %s", ErrNotActive, sub.State)
	}
	t, err := s.cfg.Topics.Get(ctx, in.ProjectID, sub.TopicID)
	if err != nil {
		return "", "", mapRepoError(err)
	}
	return t.Name, sub.Name, nil
}

// RevokeCredentials records the revocation and schedules an Account JWT push,
// which makes the NATS cluster drop connections made with the key.
func (s *Service) RevokeCredentials(ctx context.Context, projectID, userPublicKey string) error {
	if !nkeys.IsValidPublicUserKey(userPublicKey) {
		return fmt.Errorf("%w: user_public_key is not an NKey user public key", ErrInvalidArgument)
	}
	if _, err := s.cfg.Accounts.Get(ctx, projectID); err != nil {
		return mapRepoError(err)
	}
	if err := s.cfg.Revocations.Add(ctx, projectID, userPublicKey); err != nil {
		return fmt.Errorf("pubsub: record revocation: %w", err)
	}
	if _, err := s.cfg.Accounts.BumpJWTVersion(ctx, projectID); err != nil {
		return mapRepoError(err)
	}
	return nil
}

// GetUsage returns the Project's current Account usage.
func (s *Service) GetUsage(ctx context.Context, projectID string) (Usage, error) {
	acct, err := s.cfg.Accounts.Get(ctx, projectID)
	if err != nil {
		return Usage{}, mapRepoError(err)
	}
	u, err := s.cfg.Usage.Usage(ctx, accountRef(acct))
	if err != nil {
		return Usage{}, fmt.Errorf("pubsub: read usage: %w", err)
	}
	return u, nil
}

// GetLimits returns the Project's Topic and Subscription count limits with the
// live counts the create-time checks compare them to.
func (s *Service) GetLimits(ctx context.Context, projectID string) ([]ResourceLimit, error) {
	quota, err := s.cfg.Quota.QuotaFor(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("pubsub: resolve quota: %w", err)
	}
	topics, err := s.cfg.Topics.CountLive(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("pubsub: count topics: %w", err)
	}
	subs, err := s.cfg.Subscriptions.CountLive(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("pubsub: count subscriptions: %w", err)
	}
	return []ResourceLimit{
		{Resource: "topics", Limit: quota.MaxTopics, Used: topics},
		{Resource: "subscriptions", Limit: quota.MaxSubscriptions, Used: subs},
	}, nil
}
