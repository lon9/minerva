package pubsub

import "github.com/lon9/minerva/pkg/rbac"

// PubSub Service's permission_keys (docs/design/pubsub-service-design.md 5.1). They
// reach IAM's shared catalog through ServiceOperatorService.DescribeCatalog
// (ADR-0029); each key's tier decides which basic roles carry it.
const (
	PermissionTopicCreate        = "pubsub.topics.create"
	PermissionTopicRead          = "pubsub.topics.read"
	PermissionTopicUpdate        = "pubsub.topics.update"
	PermissionTopicDelete        = "pubsub.topics.delete"
	PermissionSubscriptionCreate = "pubsub.subscriptions.create"
	PermissionSubscriptionRead   = "pubsub.subscriptions.read"
	PermissionSubscriptionUpdate = "pubsub.subscriptions.update"
	PermissionSubscriptionDelete = "pubsub.subscriptions.delete"
	// The credential is the only way to publish or consume, so issuing one is a
	// write. The two kinds are separate permissions: being allowed to consume a
	// Subscription must never imply being allowed to publish to a Topic (a
	// read-style grant to another Project's principal would otherwise carry
	// write access).
	PermissionCredentialsIssuePublisher  = "pubsub.credentials.issuePublisher"
	PermissionCredentialsIssueSubscriber = "pubsub.credentials.issueSubscriber"
	PermissionCredentialsRevoke          = "pubsub.credentials.revoke"
	PermissionUsageRead                  = "pubsub.usage.read"
	// PermissionMessagePublish and PermissionMessagePeek guard the Console's
	// message check. Peeking reads tenant data, so like publishing it is a write.
	PermissionMessagePublish = "pubsub.messages.publish"
	PermissionMessagePeek    = "pubsub.messages.peek"
)

// ReadPermissionKeys only view state.
var ReadPermissionKeys = []string{
	PermissionTopicRead, PermissionSubscriptionRead, PermissionUsageRead,
}

// WritePermissionKeys create, modify or delete state, or mint access.
var WritePermissionKeys = []string{
	PermissionTopicCreate, PermissionTopicUpdate, PermissionTopicDelete,
	PermissionSubscriptionCreate, PermissionSubscriptionUpdate, PermissionSubscriptionDelete,
	PermissionCredentialsIssuePublisher, PermissionCredentialsIssueSubscriber, PermissionCredentialsRevoke,
	PermissionMessagePublish, PermissionMessagePeek,
}

// AllPermissionKeys lists every permission_key above (reads then writes), for
// cmd/iam-admin's seed-iam-permissions.
var AllPermissionKeys = append(append([]string{}, ReadPermissionKeys...), WritePermissionKeys...)

// PermissionSpecs is the catalog declaration: reads at tier=reader, writes at tier=writer.
var PermissionSpecs = append(
	permissionSpecsAtTier(ReadPermissionKeys, rbac.TierReader),
	permissionSpecsAtTier(WritePermissionKeys, rbac.TierWriter)...,
)

func permissionSpecsAtTier(keys []string, tier rbac.Tier) []rbac.PermissionSpec {
	specs := make([]rbac.PermissionSpec, len(keys))
	for i, key := range keys {
		specs[i] = rbac.PermissionSpec{Key: key, Tier: tier}
	}
	return specs
}

// SubscriberRoleName is the predefined role a consumer service self-grants on a
// Project (ADR-0098): it can find a Topic and Subscription by name and mint a
// SUBSCRIBER credential, and cannot create or delete anything or mint a
// PUBLISHER credential, so it is safe to grant to a principal of another Project.
const SubscriberRoleName = "pubsub.subscriber"

// PublisherRoleName is the matching role for a producer: find a Topic and mint a
// PUBLISHER credential, nothing more.
const PublisherRoleName = "pubsub.publisher"

// PredefinedRoleSpecs are the roles DescribeCatalog registers.
var PredefinedRoleSpecs = []rbac.PredefinedRoleSpec{
	{Name: SubscriberRoleName, PermissionKeys: []string{PermissionTopicRead, PermissionSubscriptionRead, PermissionCredentialsIssueSubscriber}},
	{Name: PublisherRoleName, PermissionKeys: []string{PermissionTopicRead, PermissionCredentialsIssuePublisher}},
}
