package pubsub_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/pubsub"
)

func TestService_PublishMessage_RequestIDBecomesTheDeduplicationID(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	headers := map[string]string{"k": "v"}
	in := pubsub.PublishInput{ProjectID: project, TopicID: topic.ID, Data: []byte("hi"), Headers: headers, RequestID: "req\r\n1"}

	_, err1 := f.svc.PublishMessage(context.Background(), in)
	_, err2 := f.svc.PublishMessage(context.Background(), in)

	require.NoError(t, err1)
	require.NoError(t, err2)
	require.Len(t, f.messages.published, 2)
	id := f.messages.published[0].headers["Nats-Msg-Id"]
	require.NotEmpty(t, id)
	require.NotContains(t, id, "\r\n", "the request_id itself must not reach the NATS header block")
	require.Equal(t, id, f.messages.published[1].headers["Nats-Msg-Id"])
	require.Equal(t, "v", f.messages.published[0].headers["k"])
	require.Equal(t, map[string]string{"k": "v"}, headers, "the caller's map is not mutated")
}

func TestService_PublishMessage_RejectsATooLongRequestID(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")

	_, err := f.svc.PublishMessage(context.Background(), pubsub.PublishInput{
		ProjectID: project, TopicID: topic.ID, Data: []byte("x"), RequestID: strings.Repeat("r", 129),
	})

	require.ErrorIs(t, err, pubsub.ErrInvalidArgument)
	require.Empty(t, f.messages.published)
}

func TestNATSBackend_PublishMessageWithTheSameDeduplicationIDStoresOneMessage(t *testing.T) {
	ctx := context.Background()
	n := startTenantNATS(t)
	b := n.backend(1)
	t.Cleanup(b.Close)
	acct := n.newProjectAccount(b)
	ensureStream(t, b, ctx, acct, ordersStream())
	headers := map[string]string{"Nats-Msg-Id": "dedup-1"}

	first, err1 := b.PublishMessage(ctx, acct, "orders", []byte("hello"), headers)
	second, err2 := b.PublishMessage(ctx, acct, "orders", []byte("hello"), headers)

	require.NoError(t, err1)
	require.NoError(t, err2)
	require.Equal(t, first, second)
}
