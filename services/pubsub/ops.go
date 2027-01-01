package pubsub

import (
	"context"
	"errors"
	"time"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/pubsubrepo"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

var (
	// ErrNotFound is returned for an unknown id, or one of another Project.
	ErrNotFound = errors.New("pubsub: not found")
	// ErrInvalidArgument is returned for a malformed name, key, role or limit.
	ErrInvalidArgument = errors.New("pubsub: invalid argument")
	// ErrNameTaken is returned when a live Topic (per Project) or Subscription
	// (per Topic) already uses the name.
	ErrNameTaken = errors.New("pubsub: name is already taken")
	// ErrNotActive is returned when the target Topic or Subscription is not ACTIVE.
	ErrNotActive = errors.New("pubsub: resource is not active")
	// ErrQuotaExceeded is returned when the Project's quota is used up.
	ErrQuotaExceeded = errors.New("pubsub: quota exceeded")
	// ErrSuspended means an operator has blocked the Project's Account.
	ErrSuspended = errors.New("pubsub: account is suspended")
)

// CreateTopicInput is the tenant-facing input of CreateTopic. Zero limits mean
// the platform default.
type CreateTopicInput struct {
	ProjectID        string
	Name             string
	RetentionSeconds int64
	MaxBytes         int64
	MaxMsgBytes      int64
	// Labels may hold only the reserved paas.dev/managed-by label (ADR-0130).
	Labels map[string]string
	// TaskID is the Task that will own the Topic (ADR-0157), "" for none.
	TaskID string
}

// UpdateTopicInput is the input of UpdateTopic: Resource carries the new values of
// the fields UpdateMask names (and the etag the caller read, if it wants the
// update to fail when the Topic changed since).
type UpdateTopicInput struct {
	ProjectID  string
	TopicID    string
	Resource   *pubsubv1.Topic
	UpdateMask *fieldmaskpb.FieldMask
}

// UpdateSubscriptionInput is the input of UpdateSubscription, shaped like
// UpdateTopicInput.
type UpdateSubscriptionInput struct {
	ProjectID      string
	SubscriptionID string
	Resource       *pubsubv1.Subscription
	UpdateMask     *fieldmaskpb.FieldMask
}

// CreateSubscriptionInput is the tenant-facing input of CreateSubscription.
// StartFrom is "ALL", "NEW" or empty (ALL). Zero limits mean the platform default.
type CreateSubscriptionInput struct {
	ProjectID      string
	TopicID        string
	Name           string
	AckWaitSeconds int64
	MaxDeliver     int32
	StartFrom      string
	// Labels may hold only the reserved paas.dev/managed-by label (ADR-0130).
	Labels map[string]string
	// TaskID is the Task that will own the Subscription (ADR-0157), "" for none.
	TaskID string
}

// IssueInput asks for one user JWT. Role is "PUBLISHER" (TopicID) or
// "SUBSCRIBER" (SubscriptionID); a zero TTL means the default.
type IssueInput struct {
	ProjectID      string
	Role           string
	TopicID        string
	SubscriptionID string
	UserPublicKey  string
	TTL            time.Duration
}

// Credentials is an issued user JWT with where to connect.
type Credentials struct {
	JWT       string
	ServerURL string
	ExpiresAt time.Time
}

// Usage is the latest sample of a Project's Account usage.
type Usage struct {
	RetainedBytes    int64
	RetainedMessages int64
	Connections      int32
	SampleTime       time.Time
}

// Ops is the subset of the service layer the Connect handler needs.
type Ops interface {
	CreateTopic(ctx context.Context, in CreateTopicInput) (pubsubrepo.Topic, error)
	GetTopic(ctx context.Context, projectID, id string) (pubsubrepo.Topic, error)
	ListTopics(ctx context.Context, projectID, name string, pageSize int, pageToken string) ([]pubsubrepo.Topic, string, error)
	UpdateTopic(ctx context.Context, in UpdateTopicInput) (pubsubrepo.Topic, error)
	DeleteTopic(ctx context.Context, projectID, id string) (pubsubrepo.Topic, error)
	CreateSubscription(ctx context.Context, in CreateSubscriptionInput) (pubsubrepo.Subscription, error)
	GetSubscription(ctx context.Context, projectID, id string) (pubsubrepo.Subscription, error)
	ListSubscriptions(ctx context.Context, projectID, topicID, name string, pageSize int, pageToken string) ([]pubsubrepo.Subscription, string, error)
	UpdateSubscription(ctx context.Context, in UpdateSubscriptionInput) (pubsubrepo.Subscription, error)
	DeleteSubscription(ctx context.Context, projectID, id string) (pubsubrepo.Subscription, error)
	IssueCredentials(ctx context.Context, in IssueInput) (Credentials, error)
	RevokeCredentials(ctx context.Context, projectID, userPublicKey string) error
	GetUsage(ctx context.Context, projectID string) (Usage, error)
	GetLimits(ctx context.Context, projectID string) ([]ResourceLimit, error)
	PublishMessage(ctx context.Context, in PublishInput) (uint64, error)
	PeekMessages(ctx context.Context, in PeekInput) (PeekResult, error)
}
