package pubsub_test

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/natsaccount"
	"github.com/lon9/minerva/services/pubsub"
)

func ordersStream() pubsub.StreamSpec {
	return pubsub.StreamSpec{
		Name:       "orders",
		MaxAge:     24 * time.Hour,
		MaxBytes:   1 << 20,
		MaxMsgSize: 1 << 10,
	}
}

func billingConsumer() pubsub.ConsumerSpec {
	return pubsub.ConsumerSpec{
		Stream:     "orders",
		Name:       "billing",
		AckWait:    30 * time.Second,
		MaxDeliver: 5,
	}
}

// jetstreamOf opens an Account-scoped JetStream handle for assertions, going
// around the backend under test.
func jetstreamOf(t testing.TB, n *tenantNATS, acct pubsub.AccountRef) jetstream.JetStream {
	t.Helper()
	conn, err := pubsub.ConnectAsAccountAdmin(context.Background(), pubsub.NATSBackendConfig{URL: n.srv.ClientURL(), Signer: n.signer}, acct)
	require.NoError(t, err)
	t.Cleanup(conn.Close)
	js, err := jetstream.New(conn)
	require.NoError(t, err)
	return js
}

func TestNATSBackend_PushAccountJWTRejectsGarbage(t *testing.T) {
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)

	err := b.PushAccountJWT(context.Background(), "ANOTANACCOUNT", "not-a-jwt")

	require.Error(t, err)
}

func TestNATSBackend_EnsureStreamCreatesTopicStream(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)

	ensureStream(t, b, ctx, acct, ordersStream())

	stream, err := jetstreamOf(t, n, acct).Stream(ctx, "orders")
	require.NoError(t, err)
	cfg := stream.CachedInfo().Config
	require.Equal(t, []string{natsaccount.StreamSubject("orders")}, cfg.Subjects)
	require.Equal(t, jetstream.LimitsPolicy, cfg.Retention)
	require.Equal(t, jetstream.FileStorage, cfg.Storage)
	require.Equal(t, jetstream.DiscardOld, cfg.Discard)
	require.Equal(t, 24*time.Hour, cfg.MaxAge)
	require.Equal(t, int64(1<<20), cfg.MaxBytes)
	require.Equal(t, int32(1<<10), cfg.MaxMsgSize)
	require.Equal(t, 2*time.Minute, cfg.Duplicates)
}

func TestNATSBackend_EnsureStreamIsIdempotentAndRepairsDrift(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())
	js := jetstreamOf(t, n, acct)
	stream, err := js.Stream(ctx, "orders")
	require.NoError(t, err)
	drifted := stream.CachedInfo().Config
	drifted.MaxBytes = 5 << 20 // someone edited the Stream by hand
	_, err = js.UpdateStream(ctx, drifted)
	require.NoError(t, err)

	ensureStream(t, b, ctx, acct, ordersStream())
	ensureStream(t, b, ctx, acct, ordersStream())

	repaired, err := js.Stream(ctx, "orders")
	require.NoError(t, err)
	require.Equal(t, int64(1<<20), repaired.CachedInfo().Config.MaxBytes)
}

func TestNATSBackend_DeleteStreamIsIdempotent(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())

	require.NoError(t, b.DeleteStream(ctx, acct, "orders"))
	require.NoError(t, b.DeleteStream(ctx, acct, "orders"))

	_, err := jetstreamOf(t, n, acct).Stream(ctx, "orders")
	require.ErrorIs(t, err, jetstream.ErrStreamNotFound)
}

func TestNATSBackend_DeleteAccountRemovesItFromTheResolver(t *testing.T) {
	// Arrange
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())

	// Act
	err := b.DeleteAccount(ctx, acct.PublicKey)

	// Assert
	require.NoError(t, err)
	_, err = pubsub.ConnectAsAccountAdmin(ctx, pubsub.NATSBackendConfig{URL: n.srv.ClientURL(), Signer: n.signer}, acct)
	require.Error(t, err, "a deleted Account must no longer accept connections")
	requireEnsureStreamFails(t, b, ctx, acct, ordersStream(), "the backend must not keep using a cached connection to a deleted Account")
}

func TestNATSBackend_DeleteAccountIsIdempotentAndAcceptsAnAccountThatWasNeverPushed(t *testing.T) {
	// Arrange
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	neverPushed, err := n.signer.NewAccountKeys(ctx)
	require.NoError(t, err)

	// Act / Assert
	require.NoError(t, b.DeleteAccount(ctx, acct.PublicKey))
	require.NoError(t, b.DeleteAccount(ctx, acct.PublicKey))
	require.NoError(t, b.DeleteAccount(ctx, neverPushed.AccountPublicKey))
}

func TestNATSBackend_DeleteAccountRejectsAMalformedKeyBeforeTouchingNATS(t *testing.T) {
	// Arrange
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)

	// Act
	err := b.DeleteAccount(context.Background(), "not-an-account-key")

	// Assert
	require.Error(t, err)
}

func TestNATSBackend_UsageReportsRetainedMessagesBytesAndConnections(t *testing.T) {
	// Arrange
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())
	ensureStream(t, b, ctx, acct, pubsub.StreamSpec{Name: "invoices", MaxAge: time.Hour, MaxBytes: 1 << 20, MaxMsgSize: 1 << 10})
	js := jetstreamOf(t, n, acct) // also keeps one connection open
	for range 3 {
		_, err := js.Publish(ctx, natsaccount.StreamSubject("orders"), []byte("order"))
		require.NoError(t, err)
	}
	_, err := js.Publish(ctx, natsaccount.StreamSubject("invoices"), []byte("invoice"))
	require.NoError(t, err)

	// Act
	usage, err := b.Usage(ctx, acct)

	// Assert
	require.NoError(t, err)
	require.Equal(t, int64(4), usage.RetainedMessages, "messages are summed over every Topic of the Account")
	require.Positive(t, usage.RetainedBytes)
	require.GreaterOrEqual(t, usage.Connections, int32(1))
	require.WithinDuration(t, time.Now(), usage.SampleTime, time.Minute)
}

func TestNATSBackend_UsageOfAnAccountThatWasNeverPushedFails(t *testing.T) {
	// Arrange
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	keys, err := n.signer.NewAccountKeys(ctx)
	require.NoError(t, err)

	// Act
	_, err = b.Usage(ctx, pubsub.AccountRef{PublicKey: keys.AccountPublicKey, SigningKeyRef: keys.SigningKeyRef})

	// Assert
	require.Error(t, err)
}

func TestNATSBackend_EnsureConsumerCreatesDurablePullConsumer(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())

	ensureConsumer(t, b, ctx, acct, billingConsumer())

	consumer, err := jetstreamOf(t, n, acct).Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	cfg := consumer.CachedInfo().Config
	require.Equal(t, "billing", cfg.Durable)
	require.Equal(t, jetstream.AckExplicitPolicy, cfg.AckPolicy)
	require.Equal(t, jetstream.DeliverAllPolicy, cfg.DeliverPolicy)
	require.Equal(t, natsaccount.StreamSubject("orders"), cfg.FilterSubject)
	require.Equal(t, 30*time.Second, cfg.AckWait)
	require.Equal(t, 5, cfg.MaxDeliver)
}

func TestNATSBackend_EnsureConsumerHonoursDeliverNew(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())
	spec := billingConsumer()
	spec.DeliverNew = true

	ensureConsumer(t, b, ctx, acct, spec)

	consumer, err := jetstreamOf(t, n, acct).Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	require.Equal(t, jetstream.DeliverNewPolicy, consumer.CachedInfo().Config.DeliverPolicy)
}

func TestNATSBackend_EnsureConsumerIsIdempotentAndRepairsMutableDrift(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())
	ensureConsumer(t, b, ctx, acct, billingConsumer())
	js := jetstreamOf(t, n, acct)
	consumer, err := js.Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	drifted := consumer.CachedInfo().Config
	drifted.MaxDeliver = 99
	_, err = js.UpdateConsumer(ctx, "orders", drifted)
	require.NoError(t, err)

	ensureConsumer(t, b, ctx, acct, billingConsumer())

	repaired, err := js.Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	require.Equal(t, 5, repaired.CachedInfo().Config.MaxDeliver)
}

func TestNATSBackend_DeleteConsumerIsIdempotentEvenWhenStreamIsGone(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())
	ensureConsumer(t, b, ctx, acct, billingConsumer())

	require.NoError(t, b.DeleteConsumer(ctx, acct, "orders", "billing"))
	require.NoError(t, b.DeleteConsumer(ctx, acct, "orders", "billing"))
	require.NoError(t, b.DeleteStream(ctx, acct, "orders"))
	require.NoError(t, b.DeleteConsumer(ctx, acct, "orders", "billing"), "deleting a Consumer of a deleted Stream is already converged")
}

func TestNATSBackend_StreamOperationsFailBeforeTheAccountJWTIsPushed(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	keys, err := n.signer.NewAccountKeys(ctx)
	require.NoError(t, err)

	_, err = b.EnsureStream(ctx, pubsub.AccountRef{PublicKey: keys.AccountPublicKey, SigningKeyRef: keys.SigningKeyRef}, ordersStream())

	require.Error(t, err)
}

func TestNATSBackend_RejectsUnsafeNamesBeforeTouchingNATS(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	badStream := ordersStream()
	badStream.Name = "orders.>" // would widen the Stream's subject
	badConsumer := billingConsumer()
	badConsumer.Name = "bill ing"
	hugeMessage := ordersStream()
	hugeMessage.MaxMsgSize = 1 << 40

	requireEnsureStreamFails(t, b, ctx, acct, badStream)
	requireEnsureStreamFails(t, b, ctx, acct, hugeMessage)
	requireEnsureConsumerFails(t, b, ctx, acct, badConsumer)
}

func TestNATSBackend_ReportsAnUnreachableCluster(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	acct := pubsub.AccountRef{PublicKey: "AUNUSED", SigningKeyRef: "unused"}
	b := pubsub.NewNATSBackend(pubsub.NATSBackendConfig{URL: "nats://127.0.0.1:1", Signer: n.signer, SystemAuth: n.sys})
	t.Cleanup(b.Close)

	require.Error(t, b.PushAccountJWT(ctx, "AUNUSED", "jwt"))
	requireEnsureStreamFails(t, b, ctx, acct, ordersStream())
	require.Error(t, b.DeleteStream(ctx, acct, "orders"))
	requireEnsureConsumerFails(t, b, ctx, acct, billingConsumer())
	require.Error(t, b.DeleteConsumer(ctx, acct, "orders", "billing"))
}

func ensureStream(t *testing.T, b *pubsub.NATSBackend, ctx context.Context, acct pubsub.AccountRef, spec pubsub.StreamSpec) bool {
	t.Helper()
	changed, err := b.EnsureStream(ctx, acct, spec)
	require.NoError(t, err)
	return changed
}

func ensureConsumer(t *testing.T, b *pubsub.NATSBackend, ctx context.Context, acct pubsub.AccountRef, spec pubsub.ConsumerSpec) bool {
	t.Helper()
	changed, err := b.EnsureConsumer(ctx, acct, spec)
	require.NoError(t, err)
	return changed
}

func requireEnsureStreamFails(t *testing.T, b *pubsub.NATSBackend, ctx context.Context, acct pubsub.AccountRef, spec pubsub.StreamSpec, msg ...any) {
	t.Helper()
	_, err := b.EnsureStream(ctx, acct, spec)
	require.Error(t, err, msg...)
}

func requireEnsureConsumerFails(t *testing.T, b *pubsub.NATSBackend, ctx context.Context, acct pubsub.AccountRef, spec pubsub.ConsumerSpec, msg ...any) {
	t.Helper()
	_, err := b.EnsureConsumer(ctx, acct, spec)
	require.Error(t, err, msg...)
}

func TestNATSBackend_EnsureStreamReportsWhetherItChangedAnything(t *testing.T) {
	// Arrange
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	js := jetstreamOf(t, n, acct)

	// Act / Assert
	require.True(t, ensureStream(t, b, ctx, acct, ordersStream()), "creating a missing Stream is a change")
	require.False(t, ensureStream(t, b, ctx, acct, ordersStream()), "a matching Stream is left alone")

	stream, err := js.Stream(ctx, "orders")
	require.NoError(t, err)
	drifted := stream.CachedInfo().Config
	drifted.MaxBytes = 5 << 20
	_, err = js.UpdateStream(ctx, drifted)
	require.NoError(t, err)
	require.True(t, ensureStream(t, b, ctx, acct, ordersStream()), "repairing an edited Stream is a change")
	require.False(t, ensureStream(t, b, ctx, acct, ordersStream()))

	require.NoError(t, js.DeleteStream(ctx, "orders"))
	require.True(t, ensureStream(t, b, ctx, acct, ordersStream()), "recreating a lost Stream is a change")
}

func TestNATSBackend_EnsureConsumerReportsWhetherItChangedAnything(t *testing.T) {
	// Arrange
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())
	js := jetstreamOf(t, n, acct)

	// Act / Assert
	require.True(t, ensureConsumer(t, b, ctx, acct, billingConsumer()))
	require.False(t, ensureConsumer(t, b, ctx, acct, billingConsumer()))

	consumer, err := js.Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	drifted := consumer.CachedInfo().Config
	drifted.MaxDeliver = 99
	_, err = js.UpdateConsumer(ctx, "orders", drifted)
	require.NoError(t, err)
	require.True(t, ensureConsumer(t, b, ctx, acct, billingConsumer()))
	require.False(t, ensureConsumer(t, b, ctx, acct, billingConsumer()))

	require.NoError(t, js.DeleteConsumer(ctx, "orders", "billing"))
	require.True(t, ensureConsumer(t, b, ctx, acct, billingConsumer()))
}

func TestNATSBackend_EnsureStreamWithNewLimitsKeepsTheRetainedMessages(t *testing.T) {
	// Arrange
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())
	js := jetstreamOf(t, n, acct)
	for range 3 {
		_, err := js.Publish(ctx, natsaccount.StreamSubject("orders"), []byte("m"))
		require.NoError(t, err)
	}
	changed := ordersStream()
	changed.MaxAge, changed.MaxBytes, changed.MaxMsgSize = time.Hour, 2<<20, 2<<10

	// Act
	didChange := ensureStream(t, b, ctx, acct, changed)

	// Assert
	require.True(t, didChange)
	stream, err := js.Stream(ctx, "orders")
	require.NoError(t, err)
	info, err := stream.Info(ctx)
	require.NoError(t, err)
	require.Equal(t, uint64(3), info.State.Msgs, "an update of the limits must not drop messages")
	require.Equal(t, time.Hour, info.Config.MaxAge)
	require.Equal(t, int64(2<<20), info.Config.MaxBytes)
	require.Equal(t, int32(2<<10), info.Config.MaxMsgSize)
}

func TestNATSBackend_EnsureConsumerWithNewLimitsKeepsDeliveryProgress(t *testing.T) {
	// Arrange
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())
	ensureConsumer(t, b, ctx, acct, billingConsumer())
	js := jetstreamOf(t, n, acct)
	for range 3 {
		_, err := js.Publish(ctx, natsaccount.StreamSubject("orders"), []byte("m"))
		require.NoError(t, err)
	}
	consumer, err := js.Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	batch, err := consumer.Fetch(2)
	require.NoError(t, err)
	for msg := range batch.Messages() {
		require.NoError(t, msg.DoubleAck(ctx))
	}
	require.NoError(t, batch.Error())
	changed := billingConsumer()
	changed.AckWait, changed.MaxDeliver = 90*time.Second, 9

	// Act
	didChange := ensureConsumer(t, b, ctx, acct, changed)

	// Assert
	require.True(t, didChange)
	updated, err := js.Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	info, err := updated.Info(ctx)
	require.NoError(t, err)
	require.Equal(t, 90*time.Second, info.Config.AckWait)
	require.Equal(t, 9, info.Config.MaxDeliver)
	require.Equal(t, uint64(2), info.AckFloor.Stream, "acknowledged progress is kept")
	require.Equal(t, uint64(1), info.NumPending, "the unread message is still waiting")
}

// A single server sets the whole disk limit of every Account aside, so a limit on the Account would
// cap the number of Projects at the server's budget divided by it. Accounts carry none; the server
// still reserves each Stream's MaxBytes and refuses the one that does not fit.
func TestNATSBackend_ASingleServerTakesProjectsUntilStreamsFillIt(t *testing.T) {
	// Arrange
	ctx := context.Background()
	n := startTenantNATS(t, func(o *server.Options) { o.JetStreamMaxStore = 32 << 20 })
	b := n.backend(1)
	t.Cleanup(b.Close)
	stream := pubsub.StreamSpec{Name: "orders", MaxAge: time.Hour, MaxBytes: 5 << 20, MaxMsgSize: 1 << 10}

	// Act: more Projects than any per-Project reservation would leave room for.
	for range 6 {
		ensureStream(t, b, ctx, n.newProjectAccount(b), stream)
	}
	_, err := b.EnsureStream(ctx, n.newProjectAccount(b), stream)

	// Assert
	require.Error(t, err, "the seventh Stream does not fit in 32MiB")
	servers, err := b.StorageCapacity(ctx)
	require.NoError(t, err)
	require.Len(t, servers, 1)
	require.Equal(t, uint64(6*5<<20), servers[0].ReservedBytes, "only the Streams are reserved")
}

// In cluster mode JetStream reserves the sum of Stream MaxBytes against each
// server's file-storage budget (the Account's MaxDiskBytes is not part of the
// check), and a Stream that does not fit is refused. StorageCapacity is how an
// operator sees that before Topics start failing.
func TestNATSBackend_StorageCapacityReportsTheBudgetAndWhatStreamsReserve(t *testing.T) {
	// Arrange
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, pubsub.StreamSpec{Name: "orders", MaxAge: time.Hour, MaxBytes: 5 << 20, MaxMsgSize: 1 << 10})

	// Act
	servers, err := b.StorageCapacity(ctx)

	// Assert
	require.NoError(t, err)
	require.Len(t, servers, 1)
	require.Positive(t, servers[0].MaxBytes, "the server's file-storage budget")
	require.GreaterOrEqual(t, servers[0].ReservedBytes, uint64(5<<20), "the Stream's MaxBytes is reserved whether or not it is used")
	require.NotEmpty(t, servers[0].Server)
}
