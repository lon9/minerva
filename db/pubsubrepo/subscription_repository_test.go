package pubsubrepo_test

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/pubsub/dbtest"
	"github.com/lon9/minerva/db/pubsubrepo"
)

type subFixture struct {
	topics *pubsubrepo.TopicRepository
	subs   *pubsubrepo.SubscriptionRepository
}

func newSubFixture(t *testing.T) subFixture {
	t.Helper()
	pool := dbtest.NewPostgres(t)
	return subFixture{
		topics: pubsubrepo.NewTopicRepository(pool),
		subs:   pubsubrepo.NewSubscriptionRepository(pool),
	}
}

func (f subFixture) activeTopic(t *testing.T, project, name string) pubsubrepo.Topic {
	t.Helper()
	topic := mustCreateTopic(t, f.topics, newTopic(project, name))
	moved, err := f.topics.TransitionState(context.Background(), topic.ID, "PENDING", "ACTIVE")
	require.NoError(t, err)
	require.True(t, moved)
	return topic
}

func newSub(project, topicID, name string) pubsubrepo.NewSubscription {
	return pubsubrepo.NewSubscription{
		ProjectID:      project,
		TopicID:        topicID,
		Name:           name,
		AckWaitSeconds: 30,
		MaxDeliver:     5,
		StartFrom:      "ALL",
	}
}

func TestSubscriptionRepository_CreateThenGetRoundTrips(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")

	created, err := f.subs.Create(ctx, newSub(project, topic.ID, "billing"))
	require.NoError(t, err)
	got, err := f.subs.Get(ctx, project, created.ID)
	require.NoError(t, err)

	require.Equal(t, created.ID, got.ID)
	require.Equal(t, topic.ID, got.TopicID)
	require.Equal(t, "billing", got.Name)
	require.Equal(t, "PENDING", got.State)
	require.Equal(t, int64(30), got.AckWaitSeconds)
	require.Equal(t, int32(5), got.MaxDeliver)
	require.Equal(t, "ALL", got.StartFrom)
}

func TestSubscriptionRepository_CreateRequiresActiveTopic(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	pending := mustCreateTopic(t, f.topics, newTopic(project, "pending"))

	_, err := f.subs.Create(ctx, newSub(project, pending.ID, "billing"))

	require.ErrorIs(t, err, pubsubrepo.ErrTopicNotActive)
}

func TestSubscriptionRepository_CreateOnTopicOfOtherProjectIsNotFound(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	topic := f.activeTopic(t, uuid.New().String(), "orders")

	_, err := f.subs.Create(ctx, newSub(uuid.New().String(), topic.ID, "billing"))

	require.ErrorIs(t, err, pubsubrepo.ErrNotFound)
}

func TestSubscriptionRepository_CreateRejectsDuplicateNameWithinTopic(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	a := f.activeTopic(t, project, "a")
	b := f.activeTopic(t, project, "b")
	_, err := f.subs.Create(ctx, newSub(project, a.ID, "billing"))
	require.NoError(t, err)

	_, dupErr := f.subs.Create(ctx, newSub(project, a.ID, "billing"))
	_, otherTopicErr := f.subs.Create(ctx, newSub(project, b.ID, "billing"))

	require.ErrorIs(t, dupErr, pubsubrepo.ErrNameTaken)
	require.NoError(t, otherTopicErr)
}

func TestSubscriptionRepository_MarkingTopicDeletingCascadesToItsSubscriptions(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	sub, err := f.subs.Create(ctx, newSub(project, topic.ID, "billing"))
	require.NoError(t, err)

	require.NoError(t, f.topics.MarkDeleting(ctx, project, topic.ID))
	got, err := f.subs.Get(ctx, project, sub.ID)

	require.NoError(t, err)
	require.Equal(t, "DELETING", got.State)
}

func TestSubscriptionRepository_MarkDeletingKeepsTopicAndOtherSubscriptions(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	doomed, err := f.subs.Create(ctx, newSub(project, topic.ID, "doomed"))
	require.NoError(t, err)
	kept, err := f.subs.Create(ctx, newSub(project, topic.ID, "kept"))
	require.NoError(t, err)

	require.NoError(t, f.subs.MarkDeleting(ctx, project, doomed.ID))

	gotKept, err := f.subs.Get(ctx, project, kept.ID)
	require.NoError(t, err)
	require.Equal(t, "PENDING", gotKept.State)
	gotTopic, err := f.topics.Get(ctx, project, topic.ID)
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", gotTopic.State)
}

func TestSubscriptionRepository_ListFiltersByTopicAndPages(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	a := f.activeTopic(t, project, "a")
	b := f.activeTopic(t, project, "b")
	for _, name := range []string{"s1", "s2", "s3"} {
		_, err := f.subs.Create(ctx, newSub(project, a.ID, name))
		require.NoError(t, err)
	}
	_, err := f.subs.Create(ctx, newSub(project, b.ID, "s1"))
	require.NoError(t, err)

	onlyA, _, err := f.subs.List(ctx, project, a.ID, "", 10, "")
	require.NoError(t, err)
	all, _, err := f.subs.List(ctx, project, "", "", 10, "")
	require.NoError(t, err)
	page, token, err := f.subs.List(ctx, project, "", "", 3, "")
	require.NoError(t, err)
	rest, token2, err := f.subs.List(ctx, project, "", "", 3, token)
	require.NoError(t, err)

	require.Len(t, onlyA, 3)
	require.Len(t, all, 4)
	require.Len(t, page, 3)
	require.NotEmpty(t, token)
	require.Len(t, rest, 1)
	require.Empty(t, token2)
}

func TestSubscriptionRepository_CountLiveExcludesDeleted(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	gone, err := f.subs.Create(ctx, newSub(project, topic.ID, "gone"))
	require.NoError(t, err)
	_, err = f.subs.Create(ctx, newSub(project, topic.ID, "stays"))
	require.NoError(t, err)
	require.NoError(t, f.subs.MarkDeleting(ctx, project, gone.ID))
	moved, err := f.subs.TransitionState(ctx, gone.ID, "DELETING", "DELETED")
	require.NoError(t, err)
	require.True(t, moved)

	count, err := f.subs.CountLive(ctx, project)

	require.NoError(t, err)
	require.Equal(t, 1, count)
}

func TestSubscriptionRepository_LeaseDueReturnsPendingSubscriptionOnlyOnce(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	created, err := f.subs.Create(ctx, newSub(project, topic.ID, "billing"))
	require.NoError(t, err)

	first, err := f.subs.LeaseDue(ctx, 10, time.Minute)
	require.NoError(t, err)
	second, err := f.subs.LeaseDue(ctx, 10, time.Minute)
	require.NoError(t, err)

	require.Len(t, first, 1)
	require.Equal(t, created.ID, first[0].ID)
	require.Empty(t, second)
}

func TestSubscriptionRepository_ConvergedActivatesThenFinishesDeletion(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	created, err := f.subs.Create(ctx, newSub(project, topic.ID, "billing"))
	require.NoError(t, err)

	activated, err := f.subs.Converged(ctx, created.ID, "PENDING", time.Hour)
	require.NoError(t, err)
	require.NoError(t, f.subs.MarkDeleting(ctx, project, created.ID))
	stale, err := f.subs.Converged(ctx, created.ID, "ACTIVE", time.Hour)
	require.NoError(t, err)
	deleted, err := f.subs.Converged(ctx, created.ID, "DELETING", time.Hour)
	require.NoError(t, err)
	_, getErr := f.subs.Get(ctx, project, created.ID)

	require.True(t, activated)
	require.False(t, stale)
	require.True(t, deleted)
	require.ErrorIs(t, getErr, pubsubrepo.ErrNotFound)
}

func TestSubscriptionRepository_RecordFailureBacksOffAndConvergedClearsIt(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	created, err := f.subs.Create(ctx, newSub(project, topic.ID, "billing"))
	require.NoError(t, err)

	require.NoError(t, f.subs.RecordFailure(ctx, created.ID, "nats down"))
	failed, err := f.subs.Get(ctx, project, created.ID)
	require.NoError(t, err)
	_, err = f.subs.Converged(ctx, created.ID, "PENDING", time.Hour)
	require.NoError(t, err)
	healed, err := f.subs.Get(ctx, project, created.ID)
	require.NoError(t, err)

	require.Equal(t, "nats down", failed.FailureReason)
	require.Equal(t, 1, failed.FailureCount)
	require.WithinDuration(t, time.Now().Add(pubsubrepo.FailureBackoffBase), failed.NextAttemptAt, 5*time.Second)
	require.Empty(t, healed.FailureReason)
	require.Zero(t, healed.FailureCount)
}

func TestSubscriptionRepository_CountByStateGroupsAllRows(t *testing.T) {
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	_, err := f.subs.Create(ctx, newSub(project, topic.ID, "a"))
	require.NoError(t, err)
	b, err := f.subs.Create(ctx, newSub(project, topic.ID, "b"))
	require.NoError(t, err)
	require.NoError(t, f.subs.MarkDeleting(ctx, project, b.ID))

	got, err := f.subs.CountByState(ctx)

	require.NoError(t, err)
	require.Equal(t, map[string]int{"PENDING": 1, "DELETING": 1}, got)
}

func TestSubscriptionRepository_ListByNameWithinATopic(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	a := f.activeTopic(t, project, "alpha")
	b := f.activeTopic(t, project, "beta")
	_, err := f.subs.Create(ctx, newSub(project, a.ID, "worker"))
	require.NoError(t, err)
	want, err := f.subs.Create(ctx, newSub(project, b.ID, "worker"))
	require.NoError(t, err)

	// Act
	got, _, err := f.subs.List(ctx, project, b.ID, "worker", 10, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, want.ID, got[0].ID)
}

func TestSubscriptionRepository_UpdateChangesLimitsAndKeepsImmutableFields(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	created, err := f.subs.Create(ctx, newSub(project, topic.ID, "worker"))
	require.NoError(t, err)

	// Act
	updated, err := f.subs.Update(ctx, project, created.ID, created.UpdatedAt, pubsubrepo.SubscriptionUpdate{
		AckWaitSeconds: 120, MaxDeliver: 9,
	})

	// Assert
	require.NoError(t, err)
	require.Equal(t, int64(120), updated.AckWaitSeconds)
	require.Equal(t, int32(9), updated.MaxDeliver)
	require.Equal(t, created.StartFrom, updated.StartFrom)
	require.Equal(t, created.TopicID, updated.TopicID)
	require.True(t, updated.UpdatedAt.After(created.UpdatedAt))
}

func TestSubscriptionRepository_UpdateWithStaleUpdatedAtIsRefused(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	created, err := f.subs.Create(ctx, newSub(project, topic.ID, "worker"))
	require.NoError(t, err)
	limits := pubsubrepo.SubscriptionUpdate{AckWaitSeconds: 60, MaxDeliver: 3}
	_, err = f.subs.Update(ctx, project, created.ID, created.UpdatedAt, limits)
	require.NoError(t, err)

	// Act
	_, err = f.subs.Update(ctx, project, created.ID, created.UpdatedAt, limits)

	// Assert
	require.ErrorIs(t, err, pubsubrepo.ErrStale)
}

func TestSubscriptionRepository_UpdateOfDeletingOrUnknownSubscriptionFails(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newSubFixture(t)
	project := uuid.New().String()
	topic := f.activeTopic(t, project, "orders")
	created, err := f.subs.Create(ctx, newSub(project, topic.ID, "worker"))
	require.NoError(t, err)
	require.NoError(t, f.subs.MarkDeleting(ctx, project, created.ID))
	deleting, err := f.subs.Get(ctx, project, created.ID)
	require.NoError(t, err)
	limits := pubsubrepo.SubscriptionUpdate{AckWaitSeconds: 60, MaxDeliver: 3}

	// Act
	_, deletingErr := f.subs.Update(ctx, project, created.ID, deleting.UpdatedAt, limits)
	_, unknownErr := f.subs.Update(ctx, project, uuid.New().String(), time.Now(), limits)

	// Assert
	require.ErrorIs(t, deletingErr, pubsubrepo.ErrNotActive)
	require.ErrorIs(t, unknownErr, pubsubrepo.ErrNotFound)
}
