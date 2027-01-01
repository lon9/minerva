package pubsub_test

import (
	"context"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/services/pubsub"
)

// fakeMessages records what the Service asks of the Tenant NATS and serves
// canned messages.
type fakeMessages struct {
	published []fakePublished
	peekCalls []fakePeek
	stored    []pubsub.Message
	ackFloor  uint64
}

type fakePublished struct {
	acct    pubsub.AccountRef
	topic   string
	data    []byte
	headers map[string]string
}

type fakePeek struct {
	topic string
	start uint64
	limit int
}

func (f *fakeMessages) PublishMessage(_ context.Context, acct pubsub.AccountRef, topic string, data []byte, headers map[string]string) (uint64, error) {
	f.published = append(f.published, fakePublished{acct, topic, data, headers})
	return uint64(len(f.published)), nil
}

func (f *fakeMessages) PeekMessages(_ context.Context, _ pubsub.AccountRef, topic string, start uint64, limit int) ([]pubsub.Message, error) {
	f.peekCalls = append(f.peekCalls, fakePeek{topic, start, limit})
	return f.stored, nil
}

func (f *fakeMessages) ConsumerAckFloor(context.Context, pubsub.AccountRef, string, string) (uint64, error) {
	return f.ackFloor, nil
}

func (f *serviceFixture) activeSubscription(t testing.TB, project string, topic pubsubrepo.Topic, name string) pubsubrepo.Subscription {
	f.t.Helper()
	sub, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: name})
	require.NoError(f.t, err)
	ok, err := f.subs.TransitionState(context.Background(), sub.ID, "PENDING", "ACTIVE")
	require.NoError(f.t, err)
	require.True(f.t, ok)
	sub.State = "ACTIVE"
	return sub
}

func TestService_PublishMessage_AppendsToTheTopicStreamOfTheProjectsAccount(t *testing.T) {
	// Arrange
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	acct, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)

	// Act
	seq, err := f.svc.PublishMessage(context.Background(), pubsub.PublishInput{
		ProjectID: project, TopicID: topic.ID, Data: []byte("hi"), Headers: map[string]string{"k": "v"},
	})

	// Assert
	require.NoError(t, err)
	require.Equal(t, uint64(1), seq)
	require.Len(t, f.messages.published, 1)
	got := f.messages.published[0]
	require.Equal(t, acct.AccountPublicKey, got.acct.PublicKey)
	require.Equal(t, "orders", got.topic)
	require.Equal(t, []byte("hi"), got.data)
	require.Equal(t, map[string]string{"k": "v"}, got.headers)
}

func TestService_PublishMessage_RejectsBadInputBeforeTouchingNATS(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	tooBig := make([]byte, topic.MaxMsgBytes+1)
	manyHeaders := map[string]string{}
	for i := range 17 {
		manyHeaders[strings.Repeat("h", i+1)] = "v"
	}
	cases := map[string]pubsub.PublishInput{
		"empty payload":      {ProjectID: project, TopicID: topic.ID},
		"payload over limit": {ProjectID: project, TopicID: topic.ID, Data: tooBig},
		"too many headers":   {ProjectID: project, TopicID: topic.ID, Data: []byte("x"), Headers: manyHeaders},
		"empty header key":   {ProjectID: project, TopicID: topic.ID, Data: []byte("x"), Headers: map[string]string{"": "v"}},
		"reserved header":    {ProjectID: project, TopicID: topic.ID, Data: []byte("x"), Headers: map[string]string{"Nats-Msg-Id": "v"}},
	}

	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := f.svc.PublishMessage(context.Background(), in)

			require.ErrorIs(t, err, pubsub.ErrInvalidArgument)
			require.Empty(t, f.messages.published)
		})
	}
}

func TestService_PublishMessage_RequiresAnActiveTopicOfTheProjectAndAnUnsuspendedAccount(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	pending, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "pending"})
	require.NoError(t, err)
	active := f.activeTopic(t, project, "orders")
	in := func(p, topicID string) pubsub.PublishInput {
		return pubsub.PublishInput{ProjectID: p, TopicID: topicID, Data: []byte("x")}
	}

	_, errPending := f.svc.PublishMessage(context.Background(), in(project, pending.ID))
	_, errOtherProject := f.svc.PublishMessage(context.Background(), in(uuid.New().String(), active.ID))
	_, err = f.accounts.Suspend(context.Background(), project, "test")
	require.NoError(t, err)
	_, errSuspended := f.svc.PublishMessage(context.Background(), in(project, active.ID))

	require.ErrorIs(t, errPending, pubsub.ErrNotActive)
	require.ErrorIs(t, errOtherProject, pubsub.ErrNotFound)
	require.ErrorIs(t, errSuspended, pubsub.ErrSuspended)
	require.Empty(t, f.messages.published)
}

func TestService_PeekMessages_ReadsFromTheRequestedSequenceWithADefaultLimit(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	f.messages.stored = []pubsub.Message{{Sequence: 5, Data: []byte("a"), PublishedAt: time.Unix(1, 0)}}

	res, err := f.svc.PeekMessages(context.Background(), pubsub.PeekInput{ProjectID: project, TopicID: topic.ID, StartSequence: 5})

	require.NoError(t, err)
	require.Equal(t, f.messages.stored, res.Messages)
	require.Zero(t, res.AckFloor)
	require.Equal(t, []fakePeek{{topic: "orders", start: 5, limit: pubsub.DefaultPeekLimit}}, f.messages.peekCalls)
}

func TestService_PeekMessages_OfASubscriptionStartsAfterItsAckFloor(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	sub := f.activeSubscription(t, project, topic, "billing")
	f.messages.ackFloor = 7

	res, err := f.svc.PeekMessages(context.Background(), pubsub.PeekInput{ProjectID: project, TopicID: topic.ID, SubscriptionID: sub.ID, Limit: 3})
	explicit, errExplicit := f.svc.PeekMessages(context.Background(), pubsub.PeekInput{ProjectID: project, TopicID: topic.ID, SubscriptionID: sub.ID, StartSequence: 2})

	require.NoError(t, err)
	require.NoError(t, errExplicit)
	require.Equal(t, uint64(7), res.AckFloor)
	require.Equal(t, uint64(7), explicit.AckFloor)
	require.Equal(t, fakePeek{topic: "orders", start: 8, limit: 3}, f.messages.peekCalls[0], "default start is ack floor + 1")
	require.Equal(t, uint64(2), f.messages.peekCalls[1].start, "an explicit start wins")
}

func TestService_PeekMessages_RejectsBadInput(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	other := f.activeTopic(t, project, "invoices")
	foreign := f.activeSubscription(t, project, other, "billing")
	pending, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "pending"})
	require.NoError(t, err)

	_, errLimit := f.svc.PeekMessages(context.Background(), pubsub.PeekInput{ProjectID: project, TopicID: topic.ID, Limit: pubsub.MaxPeekLimit + 1})
	_, errNegative := f.svc.PeekMessages(context.Background(), pubsub.PeekInput{ProjectID: project, TopicID: topic.ID, Limit: -1})
	_, errMismatch := f.svc.PeekMessages(context.Background(), pubsub.PeekInput{ProjectID: project, TopicID: topic.ID, SubscriptionID: foreign.ID})
	_, errPending := f.svc.PeekMessages(context.Background(), pubsub.PeekInput{ProjectID: project, TopicID: pending.ID})
	_, errOther := f.svc.PeekMessages(context.Background(), pubsub.PeekInput{ProjectID: uuid.New().String(), TopicID: topic.ID})

	require.ErrorIs(t, errLimit, pubsub.ErrInvalidArgument)
	require.ErrorIs(t, errNegative, pubsub.ErrInvalidArgument)
	require.ErrorIs(t, errMismatch, pubsub.ErrNotFound, "a Subscription of another Topic is not found under this one")
	require.ErrorIs(t, errPending, pubsub.ErrNotActive)
	require.ErrorIs(t, errOther, pubsub.ErrNotFound)
	require.Empty(t, f.messages.peekCalls)
}
