package pubsub

import "context"

// TopicLimits are the per-Topic retention settings. A request's zero value
// means DefaultTopicLimits; a value above MaxTopicLimits is rejected.
type TopicLimits struct {
	RetentionSeconds int64
	MaxBytes         int64
	MaxMsgBytes      int64
}

// DefaultTopicLimits applies when CreateTopic leaves a limit at zero. NATS
// reserves a Topic's MaxBytes whether or not it is used, so the default decides
// how many Topics the Tenant NATS takes; a Topic whose subscribers must survive
// a longer backlog asks for more.
func DefaultTopicLimits() TopicLimits {
	return TopicLimits{RetentionSeconds: 7 * 24 * 3600, MaxBytes: 64 << 20, MaxMsgBytes: 1 << 20}
}

// MaxTopicLimits is the largest value CreateTopic accepts.
func MaxTopicLimits() TopicLimits {
	return TopicLimits{RetentionSeconds: 30 * 24 * 3600, MaxBytes: 10 << 30, MaxMsgBytes: 8 << 20}
}

// SubscriptionLimits are the per-Subscription delivery settings.
type SubscriptionLimits struct {
	AckWaitSeconds int64
	MaxDeliver     int32
}

// DefaultSubscriptionLimits applies when CreateSubscription leaves a limit at zero.
func DefaultSubscriptionLimits() SubscriptionLimits {
	return SubscriptionLimits{AckWaitSeconds: 30, MaxDeliver: 5}
}

// MaxSubscriptionLimits is the largest value CreateSubscription accepts.
func MaxSubscriptionLimits() SubscriptionLimits {
	return SubscriptionLimits{AckWaitSeconds: 3600, MaxDeliver: 1000}
}

// ProjectQuota caps how many live Topics and Subscriptions a Project may hold.
type ProjectQuota struct {
	MaxTopics        int
	MaxSubscriptions int
}

// QuotaProvider resolves a Project's quota. It is checked against the live row
// counts at create time, so two concurrent creates can overshoot by one; the
// Account's max_streams/max_consumers (set from the same quota) is the hard
// stop in NATS.
type QuotaProvider interface {
	QuotaFor(ctx context.Context, projectID string) (ProjectQuota, error)
}

// StaticQuota gives every Project the same quota.
type StaticQuota ProjectQuota

// QuotaFor implements QuotaProvider.
func (s StaticQuota) QuotaFor(context.Context, string) (ProjectQuota, error) {
	return ProjectQuota(s), nil
}

// ResourceLimit is one count limit of a Project and how much of it is used
// (IMP-48).
type ResourceLimit struct {
	Resource string
	Limit    int
	Used     int
}
