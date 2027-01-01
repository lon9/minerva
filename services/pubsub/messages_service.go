package pubsub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"strings"

	"github.com/nats-io/nats.go"

	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/requestid"
)

// reservedHeaderPrefix is the NATS header namespace (Nats-Msg-Id,
// Nats-Expected-*, ...) that would change how JetStream treats the message.
const reservedHeaderPrefix = "nats-"

// PublishMessage appends a message to an ACTIVE Topic as the Console's publish
// test. It does not go through a credential, so it is subject to the caller's
// pubsub.messages.publish permission instead.
func (s *Service) PublishMessage(ctx context.Context, in PublishInput) (uint64, error) {
	if err := validatePublish(in); err != nil {
		return 0, err
	}
	topic, acct, err := s.activeTopicAndAccount(ctx, in.ProjectID, in.TopicID)
	if err != nil {
		return 0, err
	}
	if int64(len(in.Data)) > topic.MaxMsgBytes {
		return 0, fmt.Errorf("%w: data is %d bytes, the topic allows %d", ErrInvalidArgument, len(in.Data), topic.MaxMsgBytes)
	}
	seq, err := s.cfg.Messages.PublishMessage(ctx, accountRef(acct), topic.Name, in.Data, publishHeaders(in))
	if err != nil {
		return 0, fmt.Errorf("pubsub: publish message: %w", err)
	}
	return seq, nil
}

// publishHeaders returns the headers to publish with. A RequestID becomes the Nats-Msg-Id
// JetStream deduplicates on (one Stream per Topic, so the id is per Topic). It is hashed, so
// whatever the caller sent cannot shape the header block.
func publishHeaders(in PublishInput) map[string]string {
	if in.RequestID == "" {
		return in.Headers
	}
	headers := make(map[string]string, len(in.Headers)+1)
	maps.Copy(headers, in.Headers)
	sum := sha256.Sum256([]byte(in.RequestID))
	headers[nats.MsgIdHdr] = hex.EncodeToString(sum[:])
	return headers
}

// PeekMessages reads retained messages without consuming them.
func (s *Service) PeekMessages(ctx context.Context, in PeekInput) (PeekResult, error) {
	limit, err := resolvePeekLimit(in.Limit)
	if err != nil {
		return PeekResult{}, err
	}
	topic, acct, err := s.activeTopicAndAccount(ctx, in.ProjectID, in.TopicID)
	if err != nil {
		return PeekResult{}, err
	}
	ref := accountRef(acct)
	start := in.StartSequence
	var ackFloor uint64
	if in.SubscriptionID != "" {
		sub, err := s.cfg.Subscriptions.Get(ctx, in.ProjectID, in.SubscriptionID)
		if err != nil {
			return PeekResult{}, mapRepoError(err)
		}
		if sub.TopicID != topic.ID {
			return PeekResult{}, ErrNotFound
		}
		if sub.State != stateActive {
			return PeekResult{}, fmt.Errorf("%w: subscription is %s", ErrNotActive, sub.State)
		}
		ackFloor, err = s.cfg.Messages.ConsumerAckFloor(ctx, ref, topic.Name, sub.Name)
		if err != nil {
			return PeekResult{}, fmt.Errorf("pubsub: read subscription progress: %w", err)
		}
		if start == 0 {
			start = ackFloor + 1
		}
	}
	msgs, err := s.cfg.Messages.PeekMessages(ctx, ref, topic.Name, start, limit)
	if err != nil {
		return PeekResult{}, fmt.Errorf("pubsub: peek messages: %w", err)
	}
	return PeekResult{Messages: msgs, AckFloor: ackFloor}, nil
}

// activeTopicAndAccount resolves the Project's ACTIVE Topic and its unsuspended
// Account.
func (s *Service) activeTopicAndAccount(ctx context.Context, projectID, topicID string) (pubsubrepo.Topic, pubsubrepo.Account, error) {
	topic, err := s.cfg.Topics.Get(ctx, projectID, topicID)
	if err != nil {
		return pubsubrepo.Topic{}, pubsubrepo.Account{}, mapRepoError(err)
	}
	if topic.State != stateActive {
		return pubsubrepo.Topic{}, pubsubrepo.Account{}, fmt.Errorf("%w: topic is %s", ErrNotActive, topic.State)
	}
	acct, err := s.cfg.Accounts.Get(ctx, projectID)
	if err != nil {
		return pubsubrepo.Topic{}, pubsubrepo.Account{}, mapRepoError(err)
	}
	if acct.SuspendedAt != nil {
		return pubsubrepo.Topic{}, pubsubrepo.Account{}, ErrSuspended
	}
	return topic, acct, nil
}

func validatePublish(in PublishInput) error {
	if len(in.RequestID) > requestid.MaxLength {
		return fmt.Errorf("%w: request_id must be at most %d characters", ErrInvalidArgument, requestid.MaxLength)
	}
	if len(in.Data) == 0 {
		return fmt.Errorf("%w: data must not be empty", ErrInvalidArgument)
	}
	if len(in.Headers) > maxPublishHeaders {
		return fmt.Errorf("%w: at most %d headers", ErrInvalidArgument, maxPublishHeaders)
	}
	for k := range in.Headers {
		switch {
		case k == "" || strings.ContainsAny(k, ": \t\r\n"):
			return fmt.Errorf("%w: header name %q is not valid", ErrInvalidArgument, k)
		case strings.HasPrefix(strings.ToLower(k), reservedHeaderPrefix):
			return fmt.Errorf("%w: header names starting with %q are reserved", ErrInvalidArgument, "Nats-")
		}
	}
	return nil
}

func resolvePeekLimit(limit int) (int, error) {
	switch {
	case limit < 0 || limit > MaxPeekLimit:
		return 0, fmt.Errorf("%w: limit must be between 0 (default %d) and %d", ErrInvalidArgument, DefaultPeekLimit, MaxPeekLimit)
	case limit == 0:
		return DefaultPeekLimit, nil
	default:
		return limit, nil
	}
}
