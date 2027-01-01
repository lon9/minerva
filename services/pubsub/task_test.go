package pubsub_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/services/pubsub"
)

const taskA = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"

func (f *serviceFixture) taskTopic(t testing.TB, project, name, taskID string) pubsubrepo.Topic {
	f.t.Helper()
	topic, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: name, TaskID: taskID})
	require.NoError(f.t, err)
	f.activate(topic.ID)
	return topic
}

func (f *serviceFixture) taskSubscription(t testing.TB, project, topicID, name, taskID string) pubsubrepo.Subscription {
	f.t.Helper()
	sub, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topicID, Name: name, TaskID: taskID})
	require.NoError(f.t, err)
	return sub
}

func TestService_PurgeTask_DeletesOnlyWhatTheTaskOwns(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	ctx, project := context.Background(), uuid.NewString()
	owned := f.taskTopic(t, project, "owned", taskA)
	kept := f.taskTopic(t, project, "kept", "")
	ownedSub := f.taskSubscription(t, project, kept.ID, "owned", taskA)
	keptSub := f.taskSubscription(t, project, kept.ID, "kept", "")

	remaining, err := f.svc.PurgeTask(ctx, project, taskA)

	require.NoError(t, err)
	require.Equal(t, 2, remaining, "both are DELETING until the Converger is done")
	for _, id := range []string{owned.ID, kept.ID} {
		topic, err := f.topics.Get(ctx, project, id)
		require.NoError(t, err)
		require.Equal(t, id == owned.ID, topic.State == "DELETING", topic.Name)
	}
	for _, id := range []string{ownedSub.ID, keptSub.ID} {
		sub, err := f.subs.Get(ctx, project, id)
		require.NoError(t, err)
		require.Equal(t, id == ownedSub.ID, sub.State == "DELETING", sub.Name)
	}
}

func TestService_PurgeTask_RefusesATopicOthersSubscribeTo(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	ctx, project := context.Background(), uuid.NewString()
	owned := f.taskTopic(t, project, "shared", taskA)
	f.taskSubscription(t, project, owned.ID, "someone-else", "")

	_, err := f.svc.PurgeTask(ctx, project, taskA)

	var refusal *svcoperator.TaskRefusal
	require.ErrorAs(t, err, &refusal)
	require.Contains(t, refusal.Reason, `topic "shared"`)
	topic, err := f.topics.Get(ctx, project, owned.ID)
	require.NoError(t, err)
	require.NotEqual(t, "DELETING", topic.State)
}

func TestService_PurgeTask_IsDoneWhenNothingIsLeft(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)

	remaining, err := f.svc.PurgeTask(context.Background(), uuid.NewString(), taskA)

	require.NoError(t, err)
	require.Zero(t, remaining)
}
