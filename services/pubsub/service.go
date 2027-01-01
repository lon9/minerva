package pubsub

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/natsaccount"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// TopicRepo is the slice of pubsubrepo.TopicRepository the Service uses.
type TopicRepo interface {
	Create(ctx context.Context, n pubsubrepo.NewTopic) (pubsubrepo.Topic, error)
	Get(ctx context.Context, projectID, id string) (pubsubrepo.Topic, error)
	List(ctx context.Context, projectID, name string, pageSize int, pageToken string) ([]pubsubrepo.Topic, string, error)
	Update(ctx context.Context, projectID, id string, ifUpdatedAt time.Time, limits pubsubrepo.TopicUpdate) (pubsubrepo.Topic, error)
	CountLive(ctx context.Context, projectID string) (int, error)
	MarkDeleting(ctx context.Context, projectID, id string) error
	ListByTask(ctx context.Context, projectID, taskID string) ([]pubsubrepo.Topic, error)
	MarkTaskDeleting(ctx context.Context, projectID, id, taskID string) error
}

// SubscriptionRepo is the slice of pubsubrepo.SubscriptionRepository the Service uses.
type SubscriptionRepo interface {
	Create(ctx context.Context, n pubsubrepo.NewSubscription) (pubsubrepo.Subscription, error)
	Get(ctx context.Context, projectID, id string) (pubsubrepo.Subscription, error)
	List(ctx context.Context, projectID, topicID, name string, pageSize int, pageToken string) ([]pubsubrepo.Subscription, string, error)
	Update(ctx context.Context, projectID, id string, ifUpdatedAt time.Time, limits pubsubrepo.SubscriptionUpdate) (pubsubrepo.Subscription, error)
	CountLive(ctx context.Context, projectID string) (int, error)
	MarkDeleting(ctx context.Context, projectID, id string) error
	ListByTask(ctx context.Context, projectID, taskID string) ([]pubsubrepo.Subscription, error)
}

// AccountRepo is the slice of pubsubrepo.AccountRepository the Service uses.
type AccountRepo interface {
	Get(ctx context.Context, projectID string) (pubsubrepo.Account, error)
	Ensure(ctx context.Context, n pubsubrepo.NewAccount) (pubsubrepo.Account, error)
	BumpJWTVersion(ctx context.Context, projectID string) (int64, error)
	MarkDeleting(ctx context.Context, projectID string) error
	MarkDeleted(ctx context.Context, projectID string) error
}

// AccountDeleter removes an Account from the Tenant NATS cluster. Backend
// implementations satisfy it.
type AccountDeleter interface {
	DeleteAccount(ctx context.Context, accountPublicKey string) error
}

// RevocationAdder is the slice of pubsubrepo.RevocationRepository the Service uses.
type RevocationAdder interface {
	Add(ctx context.Context, projectID, userPublicKey string) error
}

// UsageSource reads the current usage of one Project's Account from the
// Tenant NATS cluster.
type UsageSource interface {
	Usage(ctx context.Context, acct AccountRef) (Usage, error)
}

// ServiceConfig wires a Service.
type ServiceConfig struct {
	Topics        TopicRepo
	Subscriptions SubscriptionRepo
	Accounts      AccountRepo
	Revocations   RevocationAdder
	Signer        natsaccount.Signer
	Backend       AccountDeleter
	Usage         UsageSource
	Messages      MessageStore
	Quota         QuotaProvider
	// ServerURL is the public NATS endpoint returned with each credential.
	ServerURL string
	// MaxTotalTopicBytes caps the sum of max_bytes over a Project's Topics: its storage quota
	// divided by the Stream replicas, since the quota counts every replica. NATS does not enforce
	// it. 0 means no cap. It also lowers the largest max_bytes of one Topic below
	// MaxTopicLimits, which no Topic could reach anyway.
	MaxTotalTopicBytes int64
	// Now defaults to time.Now.
	Now func() time.Time
}

// Service is the business logic behind PubSubService. Topics and
// Subscriptions are claims in Postgres; the Converger realizes them in NATS.
type Service struct {
	cfg ServiceConfig
}

var (
	_ Ops           = (*Service)(nil)
	_ ProjectPurger = (*Service)(nil)
)

// NewService returns a Service.
func NewService(cfg ServiceConfig) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{cfg: cfg}
}

func (s *Service) CreateTopic(ctx context.Context, in CreateTopicInput) (pubsubrepo.Topic, error) {
	limits, err := resolveTopicLimits(in, s.maxTopicBytes())
	if err != nil {
		return pubsubrepo.Topic{}, err
	}
	if err := natsaccount.ValidateName(in.Name); err != nil {
		return pubsubrepo.Topic{}, fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	if err := managedlabel.Validate(in.Labels); err != nil {
		return pubsubrepo.Topic{}, fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	quota, err := s.cfg.Quota.QuotaFor(ctx, in.ProjectID)
	if err != nil {
		return pubsubrepo.Topic{}, fmt.Errorf("pubsub: resolve quota: %w", err)
	}
	live, err := s.cfg.Topics.CountLive(ctx, in.ProjectID)
	if err != nil {
		return pubsubrepo.Topic{}, fmt.Errorf("pubsub: count topics: %w", err)
	}
	if live >= quota.MaxTopics {
		return pubsubrepo.Topic{}, fmt.Errorf("%w: the project already has %d of %d topics", ErrQuotaExceeded, live, quota.MaxTopics)
	}
	if _, err := s.ensureAccount(ctx, in.ProjectID); err != nil {
		return pubsubrepo.Topic{}, err
	}
	t, err := s.cfg.Topics.Create(ctx, pubsubrepo.NewTopic{
		ProjectID:        in.ProjectID,
		Name:             in.Name,
		RetentionSeconds: limits.RetentionSeconds,
		MaxBytes:         limits.MaxBytes,
		MaxMsgBytes:      limits.MaxMsgBytes,
		Labels:           in.Labels,
		MaxTotalBytes:    s.cfg.MaxTotalTopicBytes,
		TaskID:           in.TaskID,
	})
	return t, mapRepoError(err)
}

func (s *Service) GetTopic(ctx context.Context, projectID, id string) (pubsubrepo.Topic, error) {
	t, err := s.cfg.Topics.Get(ctx, projectID, id)
	return t, mapRepoError(err)
}

func (s *Service) ListTopics(ctx context.Context, projectID, name string, pageSize int, pageToken string) ([]pubsubrepo.Topic, string, error) {
	topics, next, err := s.cfg.Topics.List(ctx, projectID, name, apipage.Clamp(pageSize, defaultPageSize, maxPageSize), pageToken)
	return topics, next, mapRepoError(err)
}

// UpdateTopic changes the limits of in.Resource named in in.UpdateMask. A limit of 0 selects
// the platform default, as in CreateTopic. name is immutable (fieldmask.ErrImmutable unless set
// to the current value) and a stale etag is refused with etag.ErrMismatch. The Converger
// applies the new limits to the Stream; the messages it holds are kept.
func (s *Service) UpdateTopic(ctx context.Context, in UpdateTopicInput) (pubsubrepo.Topic, error) {
	resource := in.Resource
	if resource == nil {
		resource = &pubsubv1.Topic{}
	}
	paths, err := resolveUpdatePaths(resource, in.UpdateMask, topicUpdatablePaths)
	if err != nil {
		return pubsubrepo.Topic{}, err
	}
	current, err := s.GetTopic(ctx, in.ProjectID, in.TopicID)
	if err != nil {
		return pubsubrepo.Topic{}, err
	}
	if err := fieldmask.CheckImmutable(topicToProto(current), resource, paths); err != nil {
		return pubsubrepo.Topic{}, err
	}
	if err := etag.Check(etag.FromTime(current.UpdatedAt), resource.GetEtag()); err != nil {
		return pubsubrepo.Topic{}, err
	}
	merged := CreateTopicInput{RetentionSeconds: current.RetentionSeconds, MaxBytes: current.MaxBytes, MaxMsgBytes: current.MaxMsgBytes, Labels: current.Labels}
	for _, p := range paths {
		switch p {
		case "retention_seconds":
			merged.RetentionSeconds = resource.GetRetentionSeconds()
		case "max_bytes":
			merged.MaxBytes = resource.GetMaxBytes()
		case "max_msg_bytes":
			merged.MaxMsgBytes = resource.GetMaxMsgBytes()
		case "labels":
			merged.Labels = resource.GetLabels()
		}
	}
	// A Topic made before the cap was lowered keeps its size through other updates.
	limits, err := resolveTopicLimits(merged, max(s.maxTopicBytes(), current.MaxBytes))
	if err != nil {
		return pubsubrepo.Topic{}, err
	}
	if err := managedlabel.Validate(merged.Labels); err != nil {
		return pubsubrepo.Topic{}, fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	update := pubsubrepo.TopicUpdate{
		RetentionSeconds: limits.RetentionSeconds, MaxBytes: limits.MaxBytes, MaxMsgBytes: limits.MaxMsgBytes, Labels: merged.Labels,
	}
	if limits.MaxBytes > current.MaxBytes {
		update.MaxTotalBytes = s.cfg.MaxTotalTopicBytes
	}
	t, err := s.cfg.Topics.Update(ctx, in.ProjectID, in.TopicID, current.UpdatedAt, update)
	return t, mapRepoError(err)
}

// UpdateSubscription changes the limits of in.Resource named in in.UpdateMask, with the same
// rules as UpdateTopic. name, topic_id and start_from are immutable.
func (s *Service) UpdateSubscription(ctx context.Context, in UpdateSubscriptionInput) (pubsubrepo.Subscription, error) {
	resource := in.Resource
	if resource == nil {
		resource = &pubsubv1.Subscription{}
	}
	paths, err := resolveUpdatePaths(resource, in.UpdateMask, subscriptionUpdatablePaths)
	if err != nil {
		return pubsubrepo.Subscription{}, err
	}
	current, err := s.GetSubscription(ctx, in.ProjectID, in.SubscriptionID)
	if err != nil {
		return pubsubrepo.Subscription{}, err
	}
	if err := fieldmask.CheckImmutable(subscriptionToProto(current), resource, paths); err != nil {
		return pubsubrepo.Subscription{}, err
	}
	if err := etag.Check(etag.FromTime(current.UpdatedAt), resource.GetEtag()); err != nil {
		return pubsubrepo.Subscription{}, err
	}
	merged := CreateSubscriptionInput{AckWaitSeconds: current.AckWaitSeconds, MaxDeliver: current.MaxDeliver, Labels: current.Labels}
	for _, p := range paths {
		switch p {
		case "ack_wait_seconds":
			merged.AckWaitSeconds = resource.GetAckWaitSeconds()
		case "max_deliver":
			merged.MaxDeliver = resource.GetMaxDeliver()
		case "labels":
			merged.Labels = resource.GetLabels()
		}
	}
	limits, _, err := resolveSubscriptionLimits(merged)
	if err != nil {
		return pubsubrepo.Subscription{}, err
	}
	if err := managedlabel.Validate(merged.Labels); err != nil {
		return pubsubrepo.Subscription{}, fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	sub, err := s.cfg.Subscriptions.Update(ctx, in.ProjectID, in.SubscriptionID, current.UpdatedAt, pubsubrepo.SubscriptionUpdate{
		AckWaitSeconds: limits.AckWaitSeconds, MaxDeliver: limits.MaxDeliver, Labels: merged.Labels,
	})
	return sub, mapRepoError(err)
}

var (
	// The paths an Update may change; the immutable ones are listed too so that naming them
	// with their current value is accepted (fieldmask.CheckImmutable rejects a real change).
	topicUpdatablePaths        = []string{"name", "retention_seconds", "max_bytes", "max_msg_bytes", "labels"}
	subscriptionUpdatablePaths = []string{"name", "topic_id", "start_from", "ack_wait_seconds", "max_deliver", "labels"}
)

// resolveUpdatePaths validates the mask against the resource and refuses paths no Update can
// touch (ids, state, etag and other server-managed fields) as INVALID_ARGUMENT.
func resolveUpdatePaths(resource proto.Message, mask *fieldmaskpb.FieldMask, allowed []string) ([]string, error) {
	paths, err := fieldmask.Resolve(resource, mask)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	for _, p := range paths {
		if !slices.Contains(allowed, p) {
			return nil, fmt.Errorf("%w: %q cannot be updated (updatable: %s)", ErrInvalidArgument, p, strings.Join(allowed, ", "))
		}
	}
	return paths, nil
}

// DeleteTopic moves the Topic and its Subscriptions to DELETING; the Converger
// removes the Stream and Consumers. It is idempotent.
func (s *Service) DeleteTopic(ctx context.Context, projectID, id string) (pubsubrepo.Topic, error) {
	if err := s.cfg.Topics.MarkDeleting(ctx, projectID, id); err != nil {
		return pubsubrepo.Topic{}, mapRepoError(err)
	}
	return s.GetTopic(ctx, projectID, id)
}

func (s *Service) CreateSubscription(ctx context.Context, in CreateSubscriptionInput) (pubsubrepo.Subscription, error) {
	limits, startFrom, err := resolveSubscriptionLimits(in)
	if err != nil {
		return pubsubrepo.Subscription{}, err
	}
	if err := natsaccount.ValidateName(in.Name); err != nil {
		return pubsubrepo.Subscription{}, fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	if err := managedlabel.Validate(in.Labels); err != nil {
		return pubsubrepo.Subscription{}, fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	quota, err := s.cfg.Quota.QuotaFor(ctx, in.ProjectID)
	if err != nil {
		return pubsubrepo.Subscription{}, fmt.Errorf("pubsub: resolve quota: %w", err)
	}
	live, err := s.cfg.Subscriptions.CountLive(ctx, in.ProjectID)
	if err != nil {
		return pubsubrepo.Subscription{}, fmt.Errorf("pubsub: count subscriptions: %w", err)
	}
	if live >= quota.MaxSubscriptions {
		return pubsubrepo.Subscription{}, fmt.Errorf("%w: the project already has %d of %d subscriptions", ErrQuotaExceeded, live, quota.MaxSubscriptions)
	}
	sub, err := s.cfg.Subscriptions.Create(ctx, pubsubrepo.NewSubscription{
		ProjectID:      in.ProjectID,
		TopicID:        in.TopicID,
		Name:           in.Name,
		AckWaitSeconds: limits.AckWaitSeconds,
		MaxDeliver:     limits.MaxDeliver,
		StartFrom:      startFrom,
		Labels:         in.Labels,
		TaskID:         in.TaskID,
	})
	return sub, mapRepoError(err)
}

func (s *Service) GetSubscription(ctx context.Context, projectID, id string) (pubsubrepo.Subscription, error) {
	sub, err := s.cfg.Subscriptions.Get(ctx, projectID, id)
	return sub, mapRepoError(err)
}

func (s *Service) ListSubscriptions(ctx context.Context, projectID, topicID, name string, pageSize int, pageToken string) ([]pubsubrepo.Subscription, string, error) {
	subs, next, err := s.cfg.Subscriptions.List(ctx, projectID, topicID, name, apipage.Clamp(pageSize, defaultPageSize, maxPageSize), pageToken)
	return subs, next, mapRepoError(err)
}

// DeleteSubscription moves the Subscription to DELETING. It is idempotent.
func (s *Service) DeleteSubscription(ctx context.Context, projectID, id string) (pubsubrepo.Subscription, error) {
	if err := s.cfg.Subscriptions.MarkDeleting(ctx, projectID, id); err != nil {
		return pubsubrepo.Subscription{}, mapRepoError(err)
	}
	return s.GetSubscription(ctx, projectID, id)
}

// ensureAccount returns the Project's NATS Account, creating it with the first
// Topic. A caller that loses the creation race adopts the winner's Account and
// discards the signing key it generated.
func (s *Service) ensureAccount(ctx context.Context, projectID string) (pubsubrepo.Account, error) {
	a, err := s.cfg.Accounts.Get(ctx, projectID)
	if err == nil {
		return a, nil
	}
	if !errors.Is(err, pubsubrepo.ErrNotFound) {
		return pubsubrepo.Account{}, fmt.Errorf("pubsub: get account: %w", err)
	}
	keys, err := s.cfg.Signer.NewAccountKeys(ctx)
	if err != nil {
		return pubsubrepo.Account{}, fmt.Errorf("pubsub: create account keys: %w", err)
	}
	a, err = s.cfg.Accounts.Ensure(ctx, pubsubrepo.NewAccount{
		ProjectID:        projectID,
		AccountPublicKey: keys.AccountPublicKey,
		SigningKeyRef:    keys.SigningKeyRef,
	})
	if err != nil {
		_ = s.cfg.Signer.DeleteSigningKey(context.WithoutCancel(ctx), keys.SigningKeyRef)
		return pubsubrepo.Account{}, fmt.Errorf("pubsub: ensure account: %w", err)
	}
	if a.AccountPublicKey != keys.AccountPublicKey {
		_ = s.cfg.Signer.DeleteSigningKey(context.WithoutCancel(ctx), keys.SigningKeyRef)
	}
	return a, nil
}

func (s *Service) maxTopicBytes() int64 {
	largest := MaxTopicLimits().MaxBytes
	if s.cfg.MaxTotalTopicBytes > 0 {
		return min(s.cfg.MaxTotalTopicBytes, largest)
	}
	return largest
}

func resolveTopicLimits(in CreateTopicInput, maxBytes int64) (TopicLimits, error) {
	def, maximum := DefaultTopicLimits(), MaxTopicLimits()
	maximum.MaxBytes = maxBytes
	out := TopicLimits{RetentionSeconds: in.RetentionSeconds, MaxBytes: in.MaxBytes, MaxMsgBytes: in.MaxMsgBytes}
	checks := []struct {
		name         string
		got          *int64
		def, maximum int64
	}{
		{"retention_seconds", &out.RetentionSeconds, def.RetentionSeconds, maximum.RetentionSeconds},
		{"max_bytes", &out.MaxBytes, def.MaxBytes, maximum.MaxBytes},
		{"max_msg_bytes", &out.MaxMsgBytes, def.MaxMsgBytes, maximum.MaxMsgBytes},
	}
	for _, c := range checks {
		switch {
		case *c.got < 0 || *c.got > c.maximum:
			return TopicLimits{}, fmt.Errorf("%w: %s must be between 0 (default %d) and %d", ErrInvalidArgument, c.name, c.def, c.maximum)
		case *c.got == 0:
			*c.got = c.def
		}
	}
	return out, nil
}

func resolveSubscriptionLimits(in CreateSubscriptionInput) (SubscriptionLimits, string, error) {
	def, maximum := DefaultSubscriptionLimits(), MaxSubscriptionLimits()
	out := SubscriptionLimits{AckWaitSeconds: in.AckWaitSeconds, MaxDeliver: in.MaxDeliver}
	switch {
	case out.AckWaitSeconds < 0 || out.AckWaitSeconds > maximum.AckWaitSeconds:
		return out, "", fmt.Errorf("%w: ack_wait_seconds must be between 0 (default %d) and %d", ErrInvalidArgument, def.AckWaitSeconds, maximum.AckWaitSeconds)
	case out.AckWaitSeconds == 0:
		out.AckWaitSeconds = def.AckWaitSeconds
	}
	switch {
	case out.MaxDeliver < 0 || out.MaxDeliver > maximum.MaxDeliver:
		return out, "", fmt.Errorf("%w: max_deliver must be between 0 (default %d) and %d", ErrInvalidArgument, def.MaxDeliver, maximum.MaxDeliver)
	case out.MaxDeliver == 0:
		out.MaxDeliver = def.MaxDeliver
	}
	switch in.StartFrom {
	case "", "ALL":
		return out, "ALL", nil
	case "NEW":
		return out, "NEW", nil
	default:
		return out, "", fmt.Errorf("%w: unknown start_from %q", ErrInvalidArgument, in.StartFrom)
	}
}

// mapRepoError translates repository sentinels to the service's. Other errors
// pass through (and surface as Internal).
func mapRepoError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pubsubrepo.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, pubsubrepo.ErrNameTaken):
		return ErrNameTaken
	case errors.Is(err, pubsubrepo.ErrTopicNotActive), errors.Is(err, pubsubrepo.ErrNotActive):
		return ErrNotActive
	case errors.Is(err, pubsubrepo.ErrStale):
		return etag.ErrMismatch
	case errors.Is(err, pubsubrepo.ErrStorageExceeded):
		// The caller sees this text: leave out the repository's own prefix.
		return fmt.Errorf("%w: %s", ErrQuotaExceeded, strings.TrimPrefix(err.Error(), pubsubrepo.ErrStorageExceeded.Error()+": "))
	default:
		return err
	}
}
