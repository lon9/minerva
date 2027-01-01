package pubsubrepo_test

import (
	"context"
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/pubsub/dbtest"
	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/managedlabel"
)

var managedBy = map[string]string{managedlabel.Key: "stack-a"}

func TestTopicRepository_CreatePersistsLabels(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	n := newTopic(uuid.New().String(), "orders")
	n.Labels = managedBy

	created, err := r.Create(ctx, n)
	require.NoError(t, err)
	got, err := r.Get(ctx, n.ProjectID, created.ID)
	require.NoError(t, err)
	listed, _, err := r.List(ctx, n.ProjectID, "", 10, "")
	require.NoError(t, err)

	require.Equal(t, managedBy, created.Labels)
	require.Equal(t, managedBy, got.Labels)
	require.Len(t, listed, 1)
	require.Equal(t, managedBy, listed[0].Labels)
}

func TestTopicRepository_CreateWithoutLabelsStoresAnEmptySet(t *testing.T) {
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))

	created := mustCreateTopic(t, r, newTopic(uuid.New().String(), "orders"))

	require.Empty(t, created.Labels)
}

func TestTopicRepository_UpdateReplacesLabelsAndAdvancesTheEtag(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	created := mustCreateTopic(t, r, newTopic(uuid.New().String(), "orders"))

	updated, err := r.Update(ctx, created.ProjectID, created.ID, created.UpdatedAt, pubsubrepo.TopicUpdate{
		RetentionSeconds: created.RetentionSeconds, MaxBytes: created.MaxBytes, MaxMsgBytes: created.MaxMsgBytes, Labels: managedBy,
	})

	require.NoError(t, err)
	require.Equal(t, managedBy, updated.Labels)
	require.True(t, updated.UpdatedAt.After(created.UpdatedAt))
	cleared, err := r.Update(ctx, created.ProjectID, created.ID, updated.UpdatedAt, pubsubrepo.TopicUpdate{
		RetentionSeconds: created.RetentionSeconds, MaxBytes: created.MaxBytes, MaxMsgBytes: created.MaxMsgBytes,
	})
	require.NoError(t, err)
	require.Empty(t, cleared.Labels)
}

func TestSubscriptionRepository_CreatePersistsLabels(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	n := newSub(project, topic.ID, "billing")
	n.Labels = managedBy

	created, err := f.subs.Create(ctx, n)
	require.NoError(t, err)
	got, err := f.subs.Get(ctx, project, created.ID)
	require.NoError(t, err)

	require.Equal(t, managedBy, created.Labels)
	require.Equal(t, managedBy, got.Labels)
}

func TestSubscriptionRepository_UpdateReplacesLabelsAndAdvancesTheEtag(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	created, err := f.subs.Create(ctx, newSub(project, topic.ID, "billing"))
	require.NoError(t, err)
	require.Empty(t, created.Labels)

	updated, err := f.subs.Update(ctx, project, created.ID, created.UpdatedAt, pubsubrepo.SubscriptionUpdate{
		AckWaitSeconds: created.AckWaitSeconds, MaxDeliver: created.MaxDeliver, Labels: managedBy,
	})

	require.NoError(t, err)
	require.Equal(t, managedBy, updated.Labels)
	require.True(t, updated.UpdatedAt.After(created.UpdatedAt))
}
