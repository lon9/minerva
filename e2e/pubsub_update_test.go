package e2e

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/pubsub/dbtest"
	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/natsaccount"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/services/pubsub"
)

// TestPubSubUpdate_NewLimitsReachNATSWithoutLosingMessagesOrProgress drives UpdateTopic and
// UpdateSubscription end to end (ADR-0130): the Converger applies the new limits to the live
// Stream and Consumer, the retained messages and the Consumer's acknowledged position survive,
// and a stale etag is refused.
func TestPubSubUpdate_NewLimitsReachNATSWithoutLosingMessagesOrProgress(t *testing.T) {
	// Arrange
	ctx := context.Background()
	srv, signer, sysAuth := pubsubTenantNATS(t)
	backend := pubsub.NewNATSBackend(pubsub.NATSBackendConfig{
		URL: srv.ClientURL(), Signer: signer, SystemAuth: sysAuth, Replicas: 1,
	})
	t.Cleanup(backend.Close)
	pool := dbtest.NewPostgres(t)
	accounts := pubsubrepo.NewAccountRepository(pool)
	topics := pubsubrepo.NewTopicRepository(pool)
	subs := pubsubrepo.NewSubscriptionRepository(pool)
	revocations := pubsubrepo.NewRevocationRepository(pool)
	svc := pubsub.NewService(pubsub.ServiceConfig{
		Topics: topics, Subscriptions: subs, Accounts: accounts, Revocations: revocations,
		Signer: signer, Backend: backend, Usage: backend,
		Quota: pubsub.StaticQuota{MaxTopics: 5, MaxSubscriptions: 5}, ServerURL: srv.ClientURL(),
	})
	conv := pubsub.NewConverger(pubsub.ConvergerConfig{
		Accounts: accounts, Topics: topics, Subscriptions: subs, Revocations: revocations,
		Backend: backend, Signer: signer,
		Limits: pubsub.StaticLimits(natsaccount.AccountLimits{
			MaxConnections: 10, MaxPayloadBytes: 1 << 20, MaxStreams: 10, MaxConsumers: 10,
		}),
		Resync: time.Hour,
	})
	converge := func(done func() bool) {
		t.Helper()
		require.Eventually(t, func() bool {
			_, err := conv.RunOnce(ctx)
			require.NoError(t, err)
			return done()
		}, pubsubE2ESettleTimeout, pubsubE2EPollInterval)
	}
	project := uuid.New().String()
	topic, err := svc.CreateTopic(ctx, pubsub.CreateTopicInput{ProjectID: project, Name: "orders"})
	require.NoError(t, err)
	converge(func() bool {
		got, err := svc.GetTopic(ctx, project, topic.ID)
		return err == nil && got.State == "ACTIVE"
	})
	sub, err := svc.CreateSubscription(ctx, pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: "billing"})
	require.NoError(t, err)
	converge(func() bool {
		got, err := svc.GetSubscription(ctx, project, sub.ID)
		return err == nil && got.State == "ACTIVE"
	})

	publisher, subscriber := newPubsubClient(t), newPubsubClient(t)
	pubCred, err := svc.IssueCredentials(ctx, pubsub.IssueInput{ProjectID: project, Role: "PUBLISHER", TopicID: topic.ID, UserPublicKey: publisher.pub, TTL: 10 * time.Minute})
	require.NoError(t, err)
	subCred, err := svc.IssueCredentials(ctx, pubsub.IssueInput{ProjectID: project, Role: "SUBSCRIBER", SubscriptionID: sub.ID, UserPublicKey: subscriber.pub, TTL: 10 * time.Minute})
	require.NoError(t, err)
	pubConn, err := publisher.connect(t, pubCred.ServerURL, pubCred.JWT)
	require.NoError(t, err)
	pubJS, err := jetstream.New(pubConn)
	require.NoError(t, err)
	for range 3 {
		_, err = pubJS.Publish(ctx, natsaccount.StreamSubject("orders"), []byte("m"))
		require.NoError(t, err)
	}
	subConn, err := subscriber.connect(t, subCred.ServerURL, subCred.JWT)
	require.NoError(t, err)
	subJS, err := jetstream.New(subConn)
	require.NoError(t, err)
	consumer, err := subJS.Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(3*time.Second))
	require.NoError(t, err)
	for msg := range batch.Messages() {
		require.NoError(t, msg.DoubleAck(ctx))
	}
	require.NoError(t, batch.Error())

	// Act
	staleEtag := etag.FromTime(topic.UpdatedAt)
	updatedTopic, err := svc.UpdateTopic(ctx, pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{RetentionSeconds: 3600, MaxBytes: 2 << 20, Etag: staleEtag},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_seconds", "max_bytes"}},
	})
	require.NoError(t, err)
	_, staleErr := svc.UpdateTopic(ctx, pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{MaxBytes: 4 << 20, Etag: staleEtag},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_bytes"}},
	})
	updatedSub, err := svc.UpdateSubscription(ctx, pubsub.UpdateSubscriptionInput{
		ProjectID: project, SubscriptionID: sub.ID,
		Resource:   &pubsubv1.Subscription{AckWaitSeconds: 90, MaxDeliver: 9, Etag: etag.FromTime(sub.UpdatedAt)},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"ack_wait_seconds", "max_deliver"}},
	})
	require.NoError(t, err)

	// Assert: the new limits are in NATS ...
	acct, err := accounts.Get(ctx, project)
	require.NoError(t, err)
	admin := pubsub.AccountRef{PublicKey: acct.AccountPublicKey, SigningKeyRef: acct.SigningKeyRef}
	adminConn, err := pubsub.ConnectAsAccountAdmin(ctx, pubsub.NATSBackendConfig{URL: srv.ClientURL(), Signer: signer}, admin)
	require.NoError(t, err)
	t.Cleanup(adminConn.Close)
	adminJS, err := jetstream.New(adminConn)
	require.NoError(t, err)
	converge(func() bool {
		stream, err := adminJS.Stream(ctx, "orders")
		if err != nil {
			return false
		}
		cons, err := adminJS.Consumer(ctx, "orders", "billing")
		if err != nil {
			return false
		}
		return stream.CachedInfo().Config.MaxAge == time.Hour && cons.CachedInfo().Config.MaxDeliver == 9
	})
	stream, err := adminJS.Stream(ctx, "orders")
	require.NoError(t, err)
	info, err := stream.Info(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(2<<20), info.Config.MaxBytes)
	// ... the retained messages and the acknowledged position are untouched ...
	require.Equal(t, uint64(3), info.State.Msgs)
	cons, err := adminJS.Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	consInfo, err := cons.Info(ctx)
	require.NoError(t, err)
	require.Equal(t, 90*time.Second, consInfo.Config.AckWait)
	require.Equal(t, uint64(1), consInfo.AckFloor.Stream)
	require.Equal(t, uint64(2), consInfo.NumPending)
	// ... the stale etag was refused, and the API now reports the new values and a new etag.
	require.ErrorIs(t, staleErr, etag.ErrMismatch)
	require.Equal(t, int64(3600), updatedTopic.RetentionSeconds)
	require.NotEqual(t, staleEtag, etag.FromTime(updatedTopic.UpdatedAt))
	require.Equal(t, int32(9), updatedSub.MaxDeliver)
	require.Equal(t, "ACTIVE", updatedTopic.State, "an update does not take the Topic out of service")
}
