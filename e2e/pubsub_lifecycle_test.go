package e2e

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/pubsub/dbtest"
	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/natsaccount"
	"github.com/lon9/minerva/services/pubsub"
)

const (
	pubsubE2ESettleTimeout = 15 * time.Second
	pubsubE2EPollInterval  = 50 * time.Millisecond
)

// pubsubTenantNATS starts an embedded nats-server shaped like the Tenant
// cluster (operator mode, full NATS resolver with allow_delete, JetStream) and
// returns it with its operator signer and a system-account connection option.
func pubsubTenantNATS(t *testing.T) (*server.Server, *natsaccount.KeySigner, nats.Option) {
	t.Helper()
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	_, err := natsaccount.EnsureOperatorKey(ctx, store, "operator")
	require.NoError(t, err)
	signer, err := natsaccount.NewKeySigner(ctx, store, "operator")
	require.NoError(t, err)

	sysKeys, err := signer.NewAccountKeys(ctx)
	require.NoError(t, err)
	sysClaims := jwt.NewAccountClaims(sysKeys.AccountPublicKey)
	sysClaims.SigningKeys.Add(sysKeys.SigningPublicKey)
	sysJWT, err := signer.SignAccount(ctx, sysClaims)
	require.NoError(t, err)

	resolver, err := server.NewDirAccResolver(t.TempDir(), 1000, time.Minute, server.RenameDeleted)
	require.NoError(t, err)
	require.NoError(t, resolver.Store(sysKeys.AccountPublicKey, sysJWT))

	srv, err := server.NewServer(&server.Options{
		Host:             "127.0.0.1",
		Port:             -1,
		NoLog:            true,
		NoSigs:           true,
		JetStream:        true,
		StoreDir:         t.TempDir(),
		TrustedOperators: []*jwt.OperatorClaims{jwt.NewOperatorClaims(signer.OperatorPublicKey())},
		SystemAccount:    sysKeys.AccountPublicKey,
		AccountResolver:  resolver,
	})
	require.NoError(t, err)
	go srv.Start()
	require.True(t, srv.ReadyForConnections(10*time.Second), "nats-server did not start")
	t.Cleanup(func() { srv.Shutdown(); srv.WaitForShutdown() })

	kp, err := nkeys.CreateUser()
	require.NoError(t, err)
	pub, _ := kp.PublicKey()
	claims := jwt.NewUserClaims(pub)
	claims.IssuerAccount = sysKeys.AccountPublicKey
	token, err := signer.SignUser(ctx, sysKeys.SigningKeyRef, claims)
	require.NoError(t, err)
	seed, _ := kp.Seed()
	return srv, signer, nats.UserJWTAndSeed(token, string(seed))
}

// pubsubClient is a Project workload: its own NKey plus the credential PubSub
// issued for it.
type pubsubClient struct {
	pub  string
	seed string
}

func newPubsubClient(t *testing.T) pubsubClient {
	t.Helper()
	kp, err := nkeys.CreateUser()
	require.NoError(t, err)
	pub, err := kp.PublicKey()
	require.NoError(t, err)
	seed, err := kp.Seed()
	require.NoError(t, err)
	return pubsubClient{pub: pub, seed: string(seed)}
}

func (c pubsubClient) connect(t *testing.T, url, userJWT string) (*nats.Conn, error) {
	t.Helper()
	conn, err := nats.Connect(url, nats.UserJWTAndSeed(userJWT, c.seed), nats.CustomInboxPrefix(natsaccount.InboxPrefix(c.pub)), nats.Timeout(3*time.Second))
	if err == nil {
		t.Cleanup(conn.Close)
	}
	return conn, err
}

// TestPubSubLifecycle_CreateIssuePublishConsumeAndPurge drives the PubSub
// Service end to end against real Postgres and a real (embedded) Tenant NATS:
// Topic/Subscription claims are converged into a Stream/Consumer, credentials
// issued by the Service let a publisher and a subscriber exchange a message,
// and PurgeProject (the Project-deletion hook) tears the Account down so the
// same credentials stop working.
func TestPubSubLifecycle_CreateIssuePublishConsumeAndPurge(t *testing.T) {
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
	project := uuid.New().String()

	// Act: claim a Topic and a Subscription, wait for NATS to realize them.
	topic, err := svc.CreateTopic(ctx, pubsub.CreateTopicInput{ProjectID: project, Name: "orders"})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		_, err := conv.RunOnce(ctx)
		require.NoError(t, err)
		got, err := svc.GetTopic(ctx, project, topic.ID)
		return err == nil && got.State == "ACTIVE"
	}, pubsubE2ESettleTimeout, pubsubE2EPollInterval)
	sub, err := svc.CreateSubscription(ctx, pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: "billing"})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		_, err := conv.RunOnce(ctx)
		require.NoError(t, err)
		got, err := svc.GetSubscription(ctx, project, sub.ID)
		return err == nil && got.State == "ACTIVE"
	}, pubsubE2ESettleTimeout, pubsubE2EPollInterval)

	publisher, subscriber := newPubsubClient(t), newPubsubClient(t)
	pubCred, err := svc.IssueCredentials(ctx, pubsub.IssueInput{
		ProjectID: project, Role: "PUBLISHER", TopicID: topic.ID, UserPublicKey: publisher.pub, TTL: 10 * time.Minute,
	})
	require.NoError(t, err)
	subCred, err := svc.IssueCredentials(ctx, pubsub.IssueInput{
		ProjectID: project, Role: "SUBSCRIBER", SubscriptionID: sub.ID, UserPublicKey: subscriber.pub, TTL: 10 * time.Minute,
	})
	require.NoError(t, err)

	pubConn, err := publisher.connect(t, pubCred.ServerURL, pubCred.JWT)
	require.NoError(t, err)
	pubJS, err := jetstream.New(pubConn)
	require.NoError(t, err)
	_, err = pubJS.Publish(ctx, natsaccount.StreamSubject("orders"), []byte("order-1"))
	require.NoError(t, err)

	subConn, err := subscriber.connect(t, subCred.ServerURL, subCred.JWT)
	require.NoError(t, err)
	subJS, err := jetstream.New(subConn)
	require.NoError(t, err)
	consumer, err := subJS.Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(3*time.Second))
	require.NoError(t, err)

	// Assert: the message published with the publisher credential reaches the
	// subscriber credential's Consumer.
	var got []string
	for msg := range batch.Messages() {
		got = append(got, string(msg.Data()))
		require.NoError(t, msg.Ack())
	}
	require.NoError(t, batch.Error())
	require.Equal(t, []string{"order-1"}, got)

	// Act: Project deletion. PurgeProject is polled until the Converger has
	// removed the Streams/Consumers and the Account itself is torn down.
	require.Eventually(t, func() bool {
		remaining, err := svc.PurgeProject(ctx, project)
		require.NoError(t, err)
		if remaining > 0 {
			_, err := conv.RunOnce(ctx)
			require.NoError(t, err)
		}
		return remaining == 0
	}, pubsubE2ESettleTimeout, pubsubE2EPollInterval)

	// Assert: the Account is gone from Postgres and from NATS.
	_, err = accounts.Get(ctx, project)
	require.ErrorIs(t, err, pubsubrepo.ErrNotFound)
	require.Eventually(t, func() bool {
		conn, err := nats.Connect(srv.ClientURL(), nats.UserJWTAndSeed(pubCred.JWT, publisher.seed), nats.CustomInboxPrefix(natsaccount.InboxPrefix(publisher.pub)), nats.Timeout(2*time.Second))
		if err == nil {
			conn.Close()
		}
		return err != nil
	}, pubsubE2ESettleTimeout, pubsubE2EPollInterval, "credentials of a purged Project must stop working")
}
