package pubsub_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/pubsub/dbtest"
	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/natsaccount"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/services/pubsub"
)

const testServerURL = "tls://nats.example.test:4222"

type fakeUsage struct {
	got  pubsub.AccountRef
	resp pubsub.Usage
}

func (f *fakeUsage) Usage(_ context.Context, acct pubsub.AccountRef) (pubsub.Usage, error) {
	f.got = acct
	return f.resp, nil
}

// fakeAccountDeleter records the Accounts the Service removes from NATS.
type fakeAccountDeleter struct {
	deleted []string
	err     error
}

func (f *fakeAccountDeleter) DeleteAccount(_ context.Context, accountPublicKey string) error {
	if f.err != nil {
		return f.err
	}
	f.deleted = append(f.deleted, accountPublicKey)
	return nil
}

type serviceFixture struct {
	t           testing.TB
	svc         *pubsub.Service
	backend     *fakeAccountDeleter
	accounts    *pubsubrepo.AccountRepository
	topics      *pubsubrepo.TopicRepository
	subs        *pubsubrepo.SubscriptionRepository
	revocations *pubsubrepo.RevocationRepository
	keys        *natsaccount.MemoryKeyStore
	usage       *fakeUsage
	messages    *fakeMessages
	now         time.Time
}

func newServiceFixture(t testing.TB, quota pubsub.StaticQuota, opts ...func(*pubsub.ServiceConfig)) *serviceFixture {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	keys := natsaccount.NewMemoryKeyStore()
	_, err := natsaccount.EnsureOperatorKey(ctx, keys, "operator")
	require.NoError(t, err)
	signer, err := natsaccount.NewKeySigner(ctx, keys, "operator")
	require.NoError(t, err)

	f := &serviceFixture{
		t:           t,
		accounts:    pubsubrepo.NewAccountRepository(pool),
		topics:      pubsubrepo.NewTopicRepository(pool),
		subs:        pubsubrepo.NewSubscriptionRepository(pool),
		revocations: pubsubrepo.NewRevocationRepository(pool),
		keys:        keys,
		backend:     &fakeAccountDeleter{},
		usage:       &fakeUsage{resp: pubsub.Usage{RetainedBytes: 42, Connections: 1}},
		messages:    &fakeMessages{},
		now:         time.Unix(1_700_000_000, 0),
	}
	cfg := pubsub.ServiceConfig{
		Topics: f.topics, Subscriptions: f.subs, Accounts: f.accounts, Revocations: f.revocations,
		Signer: signer, Backend: f.backend, Usage: f.usage, Messages: f.messages, Quota: quota, ServerURL: testServerURL,
		Now: func() time.Time { return f.now },
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	f.svc = pubsub.NewService(cfg)
	return f
}

func (f *serviceFixture) activate(topicID string) {
	f.t.Helper()
	ok, err := f.topics.TransitionState(context.Background(), topicID, "PENDING", "ACTIVE")
	require.NoError(f.t, err)
	require.True(f.t, ok)
}

func (f *serviceFixture) activeTopic(t testing.TB, project, name string) pubsubrepo.Topic {
	f.t.Helper()
	topic, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: name})
	require.NoError(f.t, err)
	f.activate(topic.ID)
	topic.State = "ACTIVE"
	return topic
}

var roomyQuota = pubsub.StaticQuota{MaxTopics: 10, MaxSubscriptions: 10}

func TestService_CreateTopic_AppliesDefaultsAndCreatesTheAccountLazily(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	_, err := f.accounts.Get(context.Background(), project)
	require.ErrorIs(t, err, pubsubrepo.ErrNotFound)

	// Act
	topic, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "orders"})

	// Assert
	require.NoError(t, err)
	require.Equal(t, "PENDING", topic.State)
	defaults := pubsub.DefaultTopicLimits()
	require.Equal(t, defaults.RetentionSeconds, topic.RetentionSeconds)
	require.Equal(t, defaults.MaxBytes, topic.MaxBytes)
	require.Equal(t, defaults.MaxMsgBytes, topic.MaxMsgBytes)
	acct, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)
	require.True(t, nkeys.IsValidPublicAccountKey(acct.AccountPublicKey))
	require.Equal(t, 2, f.keys.Len(), "operator key and the new account's signing key")
}

// A Topic bigger than the Project's total could never be created, so it is refused as a
// limit of the Topic itself rather than as a used-up quota.
func TestService_CreateTopic_RefusesMoreBytesThanTheProjectTotal(t *testing.T) {
	f := newServiceFixture(t, roomyQuota, func(c *pubsub.ServiceConfig) { c.MaxTotalTopicBytes = 2 << 30 })
	project := uuid.New().String()

	_, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "big", MaxBytes: 2<<30 + 1})
	require.ErrorIs(t, err, pubsub.ErrInvalidArgument)

	_, err = f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "fits", MaxBytes: 2 << 30})
	require.NoError(t, err)
}

// NATS sets no disk limit on the Account, so the Service alone bounds the sum of a Project's Topics.
func TestService_Topics_RefuseASumBeyondTheProjectTotal(t *testing.T) {
	f := newServiceFixture(t, roomyQuota, func(c *pubsub.ServiceConfig) { c.MaxTotalTopicBytes = 2 << 30 })
	ctx := context.Background()
	project := uuid.New().String()
	first, err := f.svc.CreateTopic(ctx, pubsub.CreateTopicInput{ProjectID: project, Name: "first", MaxBytes: 1 << 30})
	require.NoError(t, err)
	_, err = f.svc.CreateTopic(ctx, pubsub.CreateTopicInput{ProjectID: project, Name: "second", MaxBytes: 1 << 30})
	require.NoError(t, err)

	_, err = f.svc.CreateTopic(ctx, pubsub.CreateTopicInput{ProjectID: project, Name: "third", MaxBytes: 1 << 30})
	require.ErrorIs(t, err, pubsub.ErrQuotaExceeded)
	require.NotContains(t, err.Error(), "pubsubrepo")

	_, err = updateTopic(t, f.svc, ctx, pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: first.ID,
		Resource:   &pubsubv1.Topic{MaxBytes: 2 << 30},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_bytes"}},
	})
	require.ErrorIs(t, err, pubsub.ErrQuotaExceeded)
}

// A Project already over a lowered total can still change its Topics, as long as none grows.
func TestService_UpdateTopic_AllowsNonGrowingUpdatesOverTheTotal(t *testing.T) {
	f := newServiceFixture(t, roomyQuota, func(c *pubsub.ServiceConfig) { c.MaxTotalTopicBytes = 1 })
	ctx := context.Background()
	project := uuid.New().String()
	topic, err := f.topics.Create(ctx, pubsubrepo.NewTopic{
		ProjectID: project, Name: "old", RetentionSeconds: 3600, MaxBytes: 1 << 30, MaxMsgBytes: 1 << 20,
	})
	require.NoError(t, err)

	updated, err := updateTopic(t, f.svc, ctx, pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{RetentionSeconds: 7200, MaxBytes: 1 << 29},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_seconds", "max_bytes"}},
	})

	require.NoError(t, err)
	require.Equal(t, int64(1<<29), updated.MaxBytes)
}

func TestService_CreateTopic_ReusesTheProjectAccount(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	_, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "orders"})
	require.NoError(t, err)
	first, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)

	// Act
	_, err = f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "invoices"})

	// Assert
	require.NoError(t, err)
	second, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)
	require.Equal(t, first.AccountPublicKey, second.AccountPublicKey)
	require.Equal(t, 2, f.keys.Len())
}

func TestService_CreateTopic_RejectsInvalidInput(t *testing.T) {
	maxTopic := pubsub.MaxTopicLimits()
	cases := []struct {
		name string
		in   pubsub.CreateTopicInput
	}{
		{"uppercase name", pubsub.CreateTopicInput{Name: "Orders"}},
		{"subject separator in name", pubsub.CreateTopicInput{Name: "a.b"}},
		{"wildcard in name", pubsub.CreateTopicInput{Name: ">"}},
		{"empty name", pubsub.CreateTopicInput{Name: ""}},
		{"negative retention", pubsub.CreateTopicInput{Name: "orders", RetentionSeconds: -1}},
		{"retention above the platform maximum", pubsub.CreateTopicInput{Name: "orders", RetentionSeconds: maxTopic.RetentionSeconds + 1}},
		{"max_bytes above the platform maximum", pubsub.CreateTopicInput{Name: "orders", MaxBytes: maxTopic.MaxBytes + 1}},
		{"max_msg_bytes above the platform maximum", pubsub.CreateTopicInput{Name: "orders", MaxMsgBytes: maxTopic.MaxMsgBytes + 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			f := newServiceFixture(t, roomyQuota)
			tc.in.ProjectID = uuid.New().String()

			// Act
			_, err := f.svc.CreateTopic(context.Background(), tc.in)

			// Assert
			require.ErrorIs(t, err, pubsub.ErrInvalidArgument)
		})
	}
}

func TestService_CreateTopic_MapsDuplicateNameToNameTaken(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	_, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "orders"})
	require.NoError(t, err)

	// Act
	_, err = f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "orders"})

	// Assert
	require.ErrorIs(t, err, pubsub.ErrNameTaken)
}

func TestService_CreateTopic_RefusesBeyondTheTopicQuotaWithoutCreatingAnAccount(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, pubsub.StaticQuota{MaxTopics: 0, MaxSubscriptions: 10})
	project := uuid.New().String()

	// Act
	_, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "orders"})

	// Assert
	require.ErrorIs(t, err, pubsub.ErrQuotaExceeded)
	_, err = f.accounts.Get(context.Background(), project)
	require.ErrorIs(t, err, pubsubrepo.ErrNotFound)
}

func TestService_GetTopic_OfAnotherProjectIsNotFound(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	topic, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: uuid.New().String(), Name: "orders"})
	require.NoError(t, err)

	// Act
	_, err = f.svc.GetTopic(context.Background(), uuid.New().String(), topic.ID)

	// Assert
	require.ErrorIs(t, err, pubsub.ErrNotFound)
}

func TestService_ListTopics_PagesWithinTheProject(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	for _, name := range []string{"a", "b", "c"} {
		_, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: name})
		require.NoError(t, err)
	}

	// Act
	page, next, err := f.svc.ListTopics(context.Background(), project, "", 2, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, page, 2)
	require.NotEmpty(t, next)
	rest, _, err := f.svc.ListTopics(context.Background(), project, "", 2, next)
	require.NoError(t, err)
	require.Len(t, rest, 1)
}

func TestService_ListTopics_AnUnspecifiedPageSizeReturnsTheTopicsNotNothing(t *testing.T) {
	// Arrange: proto3 sends page_size 0 when the caller leaves it out
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	for _, name := range []string{"a", "b", "c"} {
		_, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: name})
		require.NoError(t, err)
	}

	// Act
	topics, _, err := f.svc.ListTopics(context.Background(), project, "", 0, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, topics, 3)
}

func TestService_ListSubscriptions_AnUnspecifiedPageSizeReturnsTheSubscriptionsNotNothing(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	for _, name := range []string{"a", "b"} {
		_, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: name})
		require.NoError(t, err)
	}

	// Act
	subs, _, err := f.svc.ListSubscriptions(context.Background(), project, topic.ID, "", 0, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, subs, 2)
}

func TestService_DeleteTopic_MarksTheTopicAndItsSubscriptionsDeleting(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	sub, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: "billing"})
	require.NoError(t, err)

	// Act
	deleted, err := f.svc.DeleteTopic(context.Background(), project, topic.ID)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "DELETING", deleted.State)
	gotSub, err := f.subs.Get(context.Background(), project, sub.ID)
	require.NoError(t, err)
	require.Equal(t, "DELETING", gotSub.State)
}

func TestService_DeleteTopic_IsIdempotentAndUnknownIsNotFound(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	_, err := f.svc.DeleteTopic(context.Background(), project, topic.ID)
	require.NoError(t, err)

	// Act
	again, errAgain := f.svc.DeleteTopic(context.Background(), project, topic.ID)
	_, errUnknown := f.svc.DeleteTopic(context.Background(), project, uuid.New().String())

	// Assert
	require.NoError(t, errAgain)
	require.Equal(t, "DELETING", again.State)
	require.ErrorIs(t, errUnknown, pubsub.ErrNotFound)
}

func TestService_CreateSubscription_RequiresAnActiveTopic(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	pending, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "orders"})
	require.NoError(t, err)

	// Act
	_, errPending := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: pending.ID, Name: "billing"})
	_, errUnknown := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: uuid.New().String(), Name: "billing"})

	// Assert
	require.ErrorIs(t, errPending, pubsub.ErrNotActive)
	require.ErrorIs(t, errUnknown, pubsub.ErrNotFound)
}

func TestService_CreateSubscription_AppliesDefaults(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")

	// Act
	sub, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: "billing"})

	// Assert
	require.NoError(t, err)
	defaults := pubsub.DefaultSubscriptionLimits()
	require.Equal(t, "PENDING", sub.State)
	require.Equal(t, defaults.AckWaitSeconds, sub.AckWaitSeconds)
	require.Equal(t, defaults.MaxDeliver, sub.MaxDeliver)
	require.Equal(t, "ALL", sub.StartFrom)
}

func TestService_CreateSubscription_RejectsInvalidInputAndDuplicatesAndQuota(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, pubsub.StaticQuota{MaxTopics: 10, MaxSubscriptions: 1})
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	create := func(in pubsub.CreateSubscriptionInput) error {
		in.ProjectID, in.TopicID = project, topic.ID
		_, err := f.svc.CreateSubscription(context.Background(), in)
		return err
	}

	// Act / Assert
	require.ErrorIs(t, create(pubsub.CreateSubscriptionInput{Name: "Bad.Name"}), pubsub.ErrInvalidArgument)
	require.ErrorIs(t, create(pubsub.CreateSubscriptionInput{Name: "billing", AckWaitSeconds: -1}), pubsub.ErrInvalidArgument)
	require.ErrorIs(t, create(pubsub.CreateSubscriptionInput{Name: "billing", MaxDeliver: -1}), pubsub.ErrInvalidArgument)
	require.ErrorIs(t, create(pubsub.CreateSubscriptionInput{Name: "billing", StartFrom: "SOMETIME"}), pubsub.ErrInvalidArgument)
	require.NoError(t, create(pubsub.CreateSubscriptionInput{Name: "billing", StartFrom: "NEW"}))
	require.ErrorIs(t, create(pubsub.CreateSubscriptionInput{Name: "billing"}), pubsub.ErrQuotaExceeded, "the quota is checked before the name")
}

func TestService_CreateSubscription_DuplicateNameIsNameTaken(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	in := pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: "billing"}
	_, err := f.svc.CreateSubscription(context.Background(), in)
	require.NoError(t, err)

	// Act
	_, err = f.svc.CreateSubscription(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, pubsub.ErrNameTaken)
}

func TestService_DeleteSubscription_MarksItDeleting(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	sub, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: "billing"})
	require.NoError(t, err)

	// Act
	deleted, err := f.svc.DeleteSubscription(context.Background(), project, sub.ID)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "DELETING", deleted.State)
	_, errUnknown := f.svc.DeleteSubscription(context.Background(), project, uuid.New().String())
	require.ErrorIs(t, errUnknown, pubsub.ErrNotFound)
}

func newUserKey(t testing.TB) string {
	t.Helper()
	kp, err := nkeys.CreateUser()
	require.NoError(t, err)
	pub, err := kp.PublicKey()
	require.NoError(t, err)
	return pub
}

func TestService_IssueCredentials_PublisherIsLimitedToItsTopic(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	userKey := newUserKey(t)

	// Act
	cred, err := f.svc.IssueCredentials(context.Background(), pubsub.IssueInput{
		ProjectID: project, Role: "PUBLISHER", TopicID: topic.ID, UserPublicKey: userKey, TTL: 10 * time.Minute,
	})

	// Assert
	require.NoError(t, err)
	require.Equal(t, testServerURL, cred.ServerURL)
	require.Equal(t, f.now.Add(10*time.Minute).Unix(), cred.ExpiresAt.Unix())
	claims, err := jwt.DecodeUserClaims(cred.JWT)
	require.NoError(t, err)
	require.Equal(t, userKey, claims.Subject)
	acct, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)
	require.Equal(t, acct.AccountPublicKey, claims.IssuerAccount)
	require.Contains(t, []string(claims.Pub.Allow), natsaccount.StreamSubject("orders"))
}

func TestService_IssueCredentials_SubscriberIsLimitedToItsSubscription(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	sub, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: "billing"})
	require.NoError(t, err)
	_, err = f.subs.TransitionState(context.Background(), sub.ID, "PENDING", "ACTIVE")
	require.NoError(t, err)
	userKey := newUserKey(t)
	perms, err := natsaccount.SubscriberPermissions("orders", "billing", userKey)
	require.NoError(t, err)

	// Act
	cred, err := f.svc.IssueCredentials(context.Background(), pubsub.IssueInput{
		ProjectID: project, Role: "SUBSCRIBER", SubscriptionID: sub.ID, UserPublicKey: userKey,
	})

	// Assert
	require.NoError(t, err)
	claims, err := jwt.DecodeUserClaims(cred.JWT)
	require.NoError(t, err)
	require.ElementsMatch(t, perms.SubAllow, []string(claims.Sub.Allow))
	require.Equal(t, f.now.Add(natsaccount.DefaultTTL).Unix(), cred.ExpiresAt.Unix())
}

func TestService_IssueCredentials_RejectsBadRequests(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	pendingTopic, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "pending"})
	require.NoError(t, err)
	pendingSub, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: "billing"})
	require.NoError(t, err)
	otherProjectTopic := f.activeTopic(t, uuid.New().String(), "orders")
	key := newUserKey(t)

	cases := []struct {
		name string
		in   pubsub.IssueInput
		want error
	}{
		{"unknown role", pubsub.IssueInput{Role: "ADMIN", TopicID: topic.ID, UserPublicKey: key}, pubsub.ErrInvalidArgument},
		{"publisher without a topic", pubsub.IssueInput{Role: "PUBLISHER", UserPublicKey: key}, pubsub.ErrInvalidArgument},
		{"publisher targeting a subscription", pubsub.IssueInput{Role: "PUBLISHER", SubscriptionID: pendingSub.ID, UserPublicKey: key}, pubsub.ErrInvalidArgument},
		{"subscriber targeting a topic", pubsub.IssueInput{Role: "SUBSCRIBER", TopicID: topic.ID, UserPublicKey: key}, pubsub.ErrInvalidArgument},
		{"not an nkey", pubsub.IssueInput{Role: "PUBLISHER", TopicID: topic.ID, UserPublicKey: "not-a-key"}, pubsub.ErrInvalidArgument},
		{"an account key instead of a user key", pubsub.IssueInput{Role: "PUBLISHER", TopicID: topic.ID, UserPublicKey: "ABCD"}, pubsub.ErrInvalidArgument},
		{"ttl above the maximum", pubsub.IssueInput{Role: "PUBLISHER", TopicID: topic.ID, UserPublicKey: key, TTL: natsaccount.MaxTTL + time.Second}, pubsub.ErrInvalidArgument},
		{"negative ttl", pubsub.IssueInput{Role: "PUBLISHER", TopicID: topic.ID, UserPublicKey: key, TTL: -time.Second}, pubsub.ErrInvalidArgument},
		{"topic still pending", pubsub.IssueInput{Role: "PUBLISHER", TopicID: pendingTopic.ID, UserPublicKey: key}, pubsub.ErrNotActive},
		{"subscription still pending", pubsub.IssueInput{Role: "SUBSCRIBER", SubscriptionID: pendingSub.ID, UserPublicKey: key}, pubsub.ErrNotActive},
		{"topic of another project", pubsub.IssueInput{Role: "PUBLISHER", TopicID: otherProjectTopic.ID, UserPublicKey: key}, pubsub.ErrNotFound},
		{"unknown subscription", pubsub.IssueInput{Role: "SUBSCRIBER", SubscriptionID: uuid.New().String(), UserPublicKey: key}, pubsub.ErrNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			tc.in.ProjectID = project
			_, err := f.svc.IssueCredentials(context.Background(), tc.in)

			// Assert
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestService_RevokeCredentials_RecordsTheRevocationAndSchedulesAnAccountPush(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	f.activeTopic(t, project, "orders")
	before, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)
	key := newUserKey(t)

	// Act
	err = f.svc.RevokeCredentials(context.Background(), project, key)

	// Assert
	require.NoError(t, err)
	revs, err := f.revocations.List(context.Background(), project)
	require.NoError(t, err)
	require.Len(t, revs, 1)
	require.Equal(t, key, revs[0].UserPublicKey)
	after, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)
	require.Equal(t, before.JWTVersion+1, after.JWTVersion)
}

func TestService_RevokeCredentials_RejectsAnInvalidKeyAndAProjectWithoutAccount(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)

	// Act
	errKey := f.svc.RevokeCredentials(context.Background(), uuid.New().String(), "not-a-key")
	errNoAccount := f.svc.RevokeCredentials(context.Background(), uuid.New().String(), newUserKey(t))

	// Assert
	require.ErrorIs(t, errKey, pubsub.ErrInvalidArgument)
	require.ErrorIs(t, errNoAccount, pubsub.ErrNotFound)
}

func TestService_GetUsage_ReadsThroughTheProjectsAccount(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	f.activeTopic(t, project, "orders")
	acct, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)

	// Act
	usage, err := f.svc.GetUsage(context.Background(), project)
	_, errNoAccount := f.svc.GetUsage(context.Background(), uuid.New().String())

	// Assert
	require.NoError(t, err)
	require.Equal(t, int64(42), usage.RetainedBytes)
	require.Equal(t, acct.AccountPublicKey, f.usage.got.PublicKey)
	require.ErrorIs(t, errNoAccount, pubsub.ErrNotFound)
}

func TestService_GetLimits_ReportsLiveCountsAgainstTheQuota(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, pubsub.StaticQuota{MaxTopics: 5, MaxSubscriptions: 9})
	project := uuid.New().String()
	f.activeTopic(t, project, "orders")
	f.activeTopic(t, project, "payments")

	// Act
	limits, err := f.svc.GetLimits(context.Background(), project)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []pubsub.ResourceLimit{
		{Resource: "topics", Limit: 5, Used: 2},
		{Resource: "subscriptions", Limit: 9, Used: 0},
	}, limits)
}

// finishDeleting plays the Converger: it takes every DELETING Topic and
// Subscription of the project to DELETED.
func (f *serviceFixture) finishDeleting(project string) {
	f.t.Helper()
	ctx := context.Background()
	topics, _, err := f.topics.List(ctx, project, "", 100, "")
	require.NoError(f.t, err)
	for _, topic := range topics {
		subs, _, err := f.subs.List(ctx, project, topic.ID, "", 100, "")
		require.NoError(f.t, err)
		for _, sub := range subs {
			_, err := f.subs.TransitionState(ctx, sub.ID, "DELETING", "DELETED")
			require.NoError(f.t, err)
		}
		_, err = f.topics.TransitionState(ctx, topic.ID, "DELETING", "DELETED")
		require.NoError(f.t, err)
	}
}

func TestService_PurgeProject_StartsDeletingEveryTopicAndKeepsTheAccountUntilTheyAreGone(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	orders := f.activeTopic(t, project, "orders")
	f.activeTopic(t, project, "invoices")
	_, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: orders.ID, Name: "billing"})
	require.NoError(t, err)

	// Act
	remaining, err := f.svc.PurgeProject(context.Background(), project)

	// Assert
	require.NoError(t, err)
	require.Equal(t, 3, remaining, "two topics and one subscription are still being removed")
	topics, _, err := f.svc.ListTopics(context.Background(), project, "", 10, "")
	require.NoError(t, err)
	for _, topic := range topics {
		require.Equal(t, "DELETING", topic.State)
	}
	acct, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)
	require.Equal(t, "PENDING", acct.State, "the Account must outlive its Streams")
	require.Empty(t, f.backend.deleted)
}

func TestService_PurgeProject_TearsDownTheAccountOnceEverythingElseIsGone(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	_, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: "billing"})
	require.NoError(t, err)
	acct, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)
	_, err = f.svc.PurgeProject(context.Background(), project)
	require.NoError(t, err)
	f.finishDeleting(project)

	// Act
	remaining, err := f.svc.PurgeProject(context.Background(), project)

	// Assert
	require.NoError(t, err)
	require.Zero(t, remaining)
	require.Equal(t, []string{acct.AccountPublicKey}, f.backend.deleted)
	_, errGet := f.accounts.Get(context.Background(), project)
	require.ErrorIs(t, errGet, pubsubrepo.ErrNotFound)
	require.Equal(t, 1, f.keys.Len(), "only the operator key is left: the signing key is deleted")
}

func TestService_PurgeProject_IsIdempotentAfterCompletionAndForAProjectWithoutAnything(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	f.activeTopic(t, project, "orders")
	_, err := f.svc.PurgeProject(context.Background(), project)
	require.NoError(t, err)
	f.finishDeleting(project)
	_, err = f.svc.PurgeProject(context.Background(), project)
	require.NoError(t, err)

	// Act
	again, errAgain := f.svc.PurgeProject(context.Background(), project)
	untouched, errUntouched := f.svc.PurgeProject(context.Background(), uuid.New().String())

	// Assert
	require.NoError(t, errAgain)
	require.Zero(t, again)
	require.NoError(t, errUntouched)
	require.Zero(t, untouched)
	require.Len(t, f.backend.deleted, 1, "the Account is removed from NATS exactly once")
}

func TestService_PurgeProject_ResumesAfterTheClusterRefusedTheAccountDeletion(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	f.activeTopic(t, project, "orders")
	_, err := f.svc.PurgeProject(context.Background(), project)
	require.NoError(t, err)
	f.finishDeleting(project)
	f.backend.err = errors.New("nats unreachable")

	// Act
	_, errFailed := f.svc.PurgeProject(context.Background(), project)
	acct, errGet := f.accounts.Get(context.Background(), project)
	keysAfterFailure := f.keys.Len()
	f.backend.err = nil
	remaining, errRetry := f.svc.PurgeProject(context.Background(), project)

	// Assert
	require.Error(t, errFailed)
	require.NoError(t, errGet)
	require.Equal(t, "DELETING", acct.State, "the Account is parked as DELETING so it is not pushed again")
	require.Equal(t, 2, keysAfterFailure, "the signing key survives a failed deletion so the retry can finish")
	require.NoError(t, errRetry)
	require.Zero(t, remaining)
	require.Equal(t, []string{acct.AccountPublicKey}, f.backend.deleted)
	require.Equal(t, 1, f.keys.Len())
}

func TestService_IssueCredentials_RefusesASuspendedAccount(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	_, err := f.accounts.Suspend(context.Background(), project, "abuse")
	require.NoError(t, err)

	// Act
	_, err = f.svc.IssueCredentials(context.Background(), pubsub.IssueInput{
		ProjectID: project, Role: "PUBLISHER", TopicID: topic.ID, UserPublicKey: newUserKey(t),
	})

	// Assert
	require.ErrorIs(t, err, pubsub.ErrSuspended)
}

func topicMask(paths ...string) *fieldmaskpb.FieldMask { return &fieldmaskpb.FieldMask{Paths: paths} }

func TestService_UpdateTopic_ChangesOnlyMaskedFieldsAndRescheduledConvergence(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")

	// Act
	updated, err := updateTopic(t, f.svc, context.Background(), pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{RetentionSeconds: 7200, MaxBytes: 1},
		UpdateMask: topicMask("retention_seconds"),
	})

	// Assert
	require.NoError(t, err)
	require.Equal(t, int64(7200), updated.RetentionSeconds)
	require.Equal(t, topic.MaxBytes, updated.MaxBytes, "max_bytes is not in the mask")
	require.Equal(t, topic.MaxMsgBytes, updated.MaxMsgBytes)
	require.Equal(t, "ACTIVE", updated.State)
}

func TestService_UpdateTopic_ZeroSelectsThePlatformDefault(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "orders", RetentionSeconds: 60})
	require.NoError(t, err)

	// Act
	updated, err := updateTopic(t, f.svc, context.Background(), pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{},
		UpdateMask: topicMask("retention_seconds"),
	})

	// Assert
	require.NoError(t, err)
	require.Equal(t, pubsub.DefaultTopicLimits().RetentionSeconds, updated.RetentionSeconds)
}

func TestService_UpdateTopic_RejectsBadRequests(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	tooBig := pubsub.MaxTopicLimits().MaxBytes + 1
	cases := []struct {
		name     string
		resource *pubsubv1.Topic
		mask     *fieldmaskpb.FieldMask
		want     error
	}{
		{"empty mask", &pubsubv1.Topic{}, topicMask(), fieldmask.ErrInvalidMask},
		{"unknown path", &pubsubv1.Topic{}, topicMask("nope"), fieldmask.ErrInvalidMask},
		{"server-managed state", &pubsubv1.Topic{}, topicMask("state"), pubsub.ErrInvalidArgument},
		{"server-managed etag", &pubsubv1.Topic{}, topicMask("etag"), pubsub.ErrInvalidArgument},
		{"rename", &pubsubv1.Topic{Name: "other"}, topicMask("name"), fieldmask.ErrImmutable},
		{"limit above the maximum", &pubsubv1.Topic{MaxBytes: tooBig}, topicMask("max_bytes"), pubsub.ErrInvalidArgument},
		{"negative limit", &pubsubv1.Topic{RetentionSeconds: -1}, topicMask("retention_seconds"), pubsub.ErrInvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			_, err := updateTopic(t, f.svc, context.Background(), pubsub.UpdateTopicInput{
				ProjectID: project, TopicID: topic.ID, Resource: tc.resource, UpdateMask: tc.mask,
			})

			// Assert
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestService_UpdateTopic_SameNameIsIgnored(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")

	// Act
	updated, err := updateTopic(t, f.svc, context.Background(), pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{Name: "orders", MaxBytes: 4096},
		UpdateMask: topicMask("name", "max_bytes"),
	})

	// Assert
	require.NoError(t, err)
	require.Equal(t, "orders", updated.Name)
	require.Equal(t, int64(4096), updated.MaxBytes)
}

func TestService_UpdateTopic_EtagGuardsAgainstConcurrentChanges(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	stale := etag.FromTime(topic.UpdatedAt)
	first, err := updateTopic(t, f.svc, context.Background(), pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{MaxBytes: 4096, Etag: stale},
		UpdateMask: topicMask("max_bytes"),
	})
	require.NoError(t, err)
	require.NotEqual(t, stale, etag.FromTime(first.UpdatedAt))

	// Act
	_, staleErr := updateTopic(t, f.svc, context.Background(), pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{MaxBytes: 8192, Etag: stale},
		UpdateMask: topicMask("max_bytes"),
	})
	_, freshErr := updateTopic(t, f.svc, context.Background(), pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{MaxBytes: 8192, Etag: etag.FromTime(first.UpdatedAt)},
		UpdateMask: topicMask("max_bytes"),
	})
	_, omittedErr := f.svc.UpdateTopic(context.Background(), pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{MaxBytes: 16384},
		UpdateMask: topicMask("max_bytes"),
	})

	// Assert
	require.ErrorIs(t, staleErr, etag.ErrMismatch)
	require.NoError(t, freshErr)
	require.ErrorIs(t, omittedErr, etag.ErrRequired)
}

func TestService_UpdateTopic_OfAnotherProjectDeletingOrUnknownTopicFails(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	deleting := f.activeTopic(t, project, "old")
	_, err := f.svc.DeleteTopic(context.Background(), project, deleting.ID)
	require.NoError(t, err)
	in := func(project, id string) pubsub.UpdateTopicInput {
		return pubsub.UpdateTopicInput{ProjectID: project, TopicID: id, Resource: &pubsubv1.Topic{MaxBytes: 4096}, UpdateMask: topicMask("max_bytes")}
	}

	// Act
	_, otherProject := updateTopic(t, f.svc, context.Background(), in(uuid.New().String(), topic.ID))
	_, unknown := updateTopic(t, f.svc, context.Background(), in(project, uuid.New().String()))
	_, deletingErr := updateTopic(t, f.svc, context.Background(), in(project, deleting.ID))

	// Assert
	require.ErrorIs(t, otherProject, pubsub.ErrNotFound)
	require.ErrorIs(t, unknown, pubsub.ErrNotFound)
	require.ErrorIs(t, deletingErr, pubsub.ErrNotActive)
}

func TestService_ListTopics_FiltersByName(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	f.activeTopic(t, project, "orders")
	want := f.activeTopic(t, project, "invoices")

	// Act
	got, _, err := f.svc.ListTopics(context.Background(), project, "invoices", 0, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, want.ID, got[0].ID)
}

func TestService_UpdateSubscription_ChangesOnlyMaskedFieldsAndGuardsImmutableOnes(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	sub, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{
		ProjectID: project, TopicID: topic.ID, Name: "billing", AckWaitSeconds: 30, MaxDeliver: 5, StartFrom: "NEW",
	})
	require.NoError(t, err)
	update := func(resource *pubsubv1.Subscription, paths ...string) (pubsubrepo.Subscription, error) {
		return updateSubscription(t, f.svc, context.Background(), pubsub.UpdateSubscriptionInput{
			ProjectID: project, SubscriptionID: sub.ID, Resource: resource, UpdateMask: topicMask(paths...),
		})
	}

	// Act
	updated, err := update(&pubsubv1.Subscription{AckWaitSeconds: 90, MaxDeliver: 1}, "ack_wait_seconds")
	_, startFrom := update(&pubsubv1.Subscription{StartFrom: pubsubv1.StartFrom_START_FROM_ALL}, "start_from")
	_, topicID := update(&pubsubv1.Subscription{TopicId: uuid.New().String()}, "topic_id")
	_, rename := update(&pubsubv1.Subscription{Name: "other"}, "name")
	_, same := update(&pubsubv1.Subscription{Name: "billing", StartFrom: pubsubv1.StartFrom_START_FROM_NEW, MaxDeliver: 7}, "name", "start_from", "max_deliver")
	_, tooMany := update(&pubsubv1.Subscription{MaxDeliver: pubsub.MaxSubscriptionLimits().MaxDeliver + 1}, "max_deliver")
	_, managed := update(&pubsubv1.Subscription{}, "state")

	// Assert
	require.NoError(t, err)
	require.Equal(t, int64(90), updated.AckWaitSeconds)
	require.Equal(t, int32(5), updated.MaxDeliver, "max_deliver is not in the mask")
	require.Equal(t, "NEW", updated.StartFrom)
	require.ErrorIs(t, startFrom, fieldmask.ErrImmutable)
	require.ErrorIs(t, topicID, fieldmask.ErrImmutable)
	require.ErrorIs(t, rename, fieldmask.ErrImmutable)
	require.NoError(t, same)
	require.ErrorIs(t, tooMany, pubsub.ErrInvalidArgument)
	require.ErrorIs(t, managed, pubsub.ErrInvalidArgument)
}

func TestService_UpdateSubscription_EtagAndDeletingAndNameFilter(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	sub, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: "billing"})
	require.NoError(t, err)
	other, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: "audit"})
	require.NoError(t, err)
	stale := etag.FromTime(sub.UpdatedAt)
	_, err = updateSubscription(t, f.svc, context.Background(), pubsub.UpdateSubscriptionInput{
		ProjectID: project, SubscriptionID: sub.ID, Resource: &pubsubv1.Subscription{MaxDeliver: 2}, UpdateMask: topicMask("max_deliver"),
	})
	require.NoError(t, err)
	_, err = f.svc.DeleteSubscription(context.Background(), project, other.ID)
	require.NoError(t, err)

	// Act
	_, staleErr := updateSubscription(t, f.svc, context.Background(), pubsub.UpdateSubscriptionInput{
		ProjectID: project, SubscriptionID: sub.ID, Resource: &pubsubv1.Subscription{MaxDeliver: 3, Etag: stale}, UpdateMask: topicMask("max_deliver"),
	})
	_, deletingErr := updateSubscription(t, f.svc, context.Background(), pubsub.UpdateSubscriptionInput{
		ProjectID: project, SubscriptionID: other.ID, Resource: &pubsubv1.Subscription{MaxDeliver: 3}, UpdateMask: topicMask("max_deliver"),
	})
	named, _, listErr := f.svc.ListSubscriptions(context.Background(), project, topic.ID, "billing", 0, "")

	// Assert
	require.ErrorIs(t, staleErr, etag.ErrMismatch)
	require.ErrorIs(t, deletingErr, pubsub.ErrNotActive)
	require.NoError(t, listErr)
	require.Len(t, named, 1)
	require.Equal(t, sub.ID, named[0].ID)
}
