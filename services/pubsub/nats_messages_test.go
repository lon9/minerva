package pubsub_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/pubsub"
)

func TestNATSBackend_PublishMessageStoresItInTheTopicStream(t *testing.T) {
	// Arrange
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())

	// Act
	first, err := b.PublishMessage(ctx, acct, "orders", []byte("hello"), map[string]string{"k": "v"})
	require.NoError(t, err)
	second, err := b.PublishMessage(ctx, acct, "orders", []byte("world"), nil)

	// Assert
	require.NoError(t, err)
	require.Equal(t, uint64(1), first)
	require.Equal(t, uint64(2), second)
	stream, err := jetstreamOf(t, n, acct).Stream(ctx, "orders")
	require.NoError(t, err)
	require.Equal(t, uint64(2), stream.CachedInfo().State.Msgs)
}

func TestNATSBackend_PublishMessageToAMissingTopicStreamFails(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)

	_, err := b.PublishMessage(ctx, acct, "orders", []byte("x"), nil)

	require.Error(t, err)
}

func TestNATSBackend_PeekMessagesReadsFromTheStartSequenceWithoutConsuming(t *testing.T) {
	// Arrange
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())
	ensureConsumer(t, b, ctx, acct, billingConsumer())
	for _, body := range []string{"a", "b", "c"} {
		_, err := b.PublishMessage(ctx, acct, "orders", []byte(body), map[string]string{"h": body})
		require.NoError(t, err)
	}

	// Act
	msgs, err := b.PeekMessages(ctx, acct, "orders", 2, 10)

	// Assert
	require.NoError(t, err)
	require.Len(t, msgs, 2)
	require.Equal(t, uint64(2), msgs[0].Sequence)
	require.Equal(t, []byte("b"), msgs[0].Data)
	require.Equal(t, "b", msgs[0].Headers["h"])
	require.Equal(t, uint64(3), msgs[1].Sequence)
	require.False(t, msgs[0].PublishedAt.IsZero())
	consumer, err := jetstreamOf(t, n, acct).Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	info, err := consumer.Info(ctx)
	require.NoError(t, err)
	require.Zero(t, info.Delivered.Stream, "peeking must not advance the Subscription")
	require.Zero(t, info.AckFloor.Stream)
}

func TestNATSBackend_PeekMessagesHonoursTheLimitAndReturnsNothingPastTheEnd(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())
	for range 3 {
		_, err := b.PublishMessage(ctx, acct, "orders", []byte("m"), nil)
		require.NoError(t, err)
	}

	limited, err := b.PeekMessages(ctx, acct, "orders", 1, 2)
	require.NoError(t, err)
	past, err := b.PeekMessages(ctx, acct, "orders", 10, 5)

	require.NoError(t, err)
	require.Len(t, limited, 2)
	require.Empty(t, past)
}

func TestNATSBackend_ConsumerAckFloorTracksAcknowledgedMessages(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())
	ensureConsumer(t, b, ctx, acct, billingConsumer())
	for range 3 {
		_, err := b.PublishMessage(ctx, acct, "orders", []byte("m"), nil)
		require.NoError(t, err)
	}
	before, err := b.ConsumerAckFloor(ctx, acct, "orders", "billing")
	require.NoError(t, err)
	consumer, err := jetstreamOf(t, n, acct).Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	batch, err := consumer.Fetch(1)
	require.NoError(t, err)
	for msg := range batch.Messages() {
		require.NoError(t, msg.DoubleAck(ctx))
	}

	after, err := b.ConsumerAckFloor(ctx, acct, "orders", "billing")

	require.NoError(t, err)
	require.Zero(t, before)
	require.NoError(t, err)
	require.Equal(t, uint64(1), after)
}

var _ pubsub.MessageStore = (*pubsub.NATSBackend)(nil)
