package pubsub_test

import (
	"context"
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/managedlabel"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/services/pubsub"
)

var managedByStackA = map[string]string{managedlabel.Key: "stack-a"}

func TestService_CreateTopic_StoresTheManagedByLabel(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)

	topic, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{
		ProjectID: uuid.New().String(), Name: "orders", Labels: managedByStackA,
	})

	require.NoError(t, err)
	require.Equal(t, managedByStackA, topic.Labels)
}

func TestService_CreateTopic_RejectsAnyOtherLabelKey(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)

	_, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{
		ProjectID: uuid.New().String(), Name: "orders", Labels: map[string]string{"team": "x"},
	})

	require.ErrorIs(t, err, pubsub.ErrInvalidArgument)
}

func TestService_UpdateTopic_SetsLabelsAndKeepsTheLimits(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")

	updated, err := updateTopic(t, f.svc, context.Background(), pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{Labels: managedByStackA},
		UpdateMask: topicMask("labels"),
	})

	require.NoError(t, err)
	require.Equal(t, managedByStackA, updated.Labels)
	require.Equal(t, topic.RetentionSeconds, updated.RetentionSeconds)
	require.Equal(t, topic.MaxBytes, updated.MaxBytes)
}

func TestService_UpdateTopic_ALimitsOnlyMaskKeepsTheLabels(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic, err := f.svc.CreateTopic(context.Background(), pubsub.CreateTopicInput{ProjectID: project, Name: "orders", Labels: managedByStackA})
	require.NoError(t, err)

	updated, err := updateTopic(t, f.svc, context.Background(), pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{RetentionSeconds: 7200},
		UpdateMask: topicMask("retention_seconds"),
	})

	require.NoError(t, err)
	require.Equal(t, int64(7200), updated.RetentionSeconds)
	require.Equal(t, managedByStackA, updated.Labels, "a field outside the mask keeps its value")
}

func TestService_UpdateTopic_RejectsAnyOtherLabelKeyAndChangesNothing(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")

	_, err := updateTopic(t, f.svc, context.Background(), pubsub.UpdateTopicInput{
		ProjectID: project, TopicID: topic.ID,
		Resource:   &pubsubv1.Topic{Labels: map[string]string{"team": "x"}},
		UpdateMask: topicMask("labels"),
	})

	require.ErrorIs(t, err, pubsub.ErrInvalidArgument)
	got, err := f.svc.GetTopic(context.Background(), project, topic.ID)
	require.NoError(t, err)
	require.Empty(t, got.Labels)
}

func TestService_CreateSubscription_StoresTheManagedByLabelAndRejectsOthers(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")

	sub, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{
		ProjectID: project, TopicID: topic.ID, Name: "billing", Labels: managedByStackA,
	})
	_, badErr := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{
		ProjectID: project, TopicID: topic.ID, Name: "audit", Labels: map[string]string{"team": "x"},
	})

	require.NoError(t, err)
	require.Equal(t, managedByStackA, sub.Labels)
	require.ErrorIs(t, badErr, pubsub.ErrInvalidArgument)
}

func TestService_UpdateSubscription_SetsLabelsKeepsLimitsAndKeepsLabelsOnALimitsUpdate(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	sub := f.activeSubscription(t, project, topic, "billing")

	labeled, err := updateSubscription(t, f.svc, context.Background(), pubsub.UpdateSubscriptionInput{
		ProjectID: project, SubscriptionID: sub.ID,
		Resource:   &pubsubv1.Subscription{Labels: managedByStackA},
		UpdateMask: topicMask("labels"),
	})
	require.NoError(t, err)
	retuned, err := updateSubscription(t, f.svc, context.Background(), pubsub.UpdateSubscriptionInput{
		ProjectID: project, SubscriptionID: sub.ID,
		Resource:   &pubsubv1.Subscription{MaxDeliver: 9, Etag: ""},
		UpdateMask: topicMask("max_deliver"),
	})

	require.NoError(t, err)
	require.Equal(t, managedByStackA, labeled.Labels)
	require.Equal(t, sub.AckWaitSeconds, labeled.AckWaitSeconds)
	require.Equal(t, int32(9), retuned.MaxDeliver)
	require.Equal(t, managedByStackA, retuned.Labels)
}

func TestService_UpdateSubscription_RejectsAnyOtherLabelKeyAndChangesNothing(t *testing.T) {
	f := newServiceFixture(t, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	sub := f.activeSubscription(t, project, topic, "billing")

	_, err := updateSubscription(t, f.svc, context.Background(), pubsub.UpdateSubscriptionInput{
		ProjectID: project, SubscriptionID: sub.ID,
		Resource:   &pubsubv1.Subscription{Labels: map[string]string{"team": "x"}},
		UpdateMask: topicMask("labels"),
	})

	require.ErrorIs(t, err, pubsub.ErrInvalidArgument)
	got, err := f.svc.GetSubscription(context.Background(), project, sub.ID)
	require.NoError(t, err)
	require.Empty(t, got.Labels)
}
