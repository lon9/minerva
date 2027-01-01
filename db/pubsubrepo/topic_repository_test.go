package pubsubrepo_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/pubsub/dbtest"
	"github.com/lon9/minerva/db/pubsubrepo"
)

func newTopic(projectID, name string) pubsubrepo.NewTopic {
	return pubsubrepo.NewTopic{
		ProjectID:        projectID,
		Name:             name,
		RetentionSeconds: 86400,
		MaxBytes:         1 << 20,
		MaxMsgBytes:      1 << 10,
	}
}

func mustCreateTopic(t *testing.T, r *pubsubrepo.TopicRepository, n pubsubrepo.NewTopic) pubsubrepo.Topic {
	t.Helper()
	topic, err := r.Create(context.Background(), n)
	require.NoError(t, err)
	return topic
}

func TestTopicRepository_CreateThenGetRoundTrips(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	n := newTopic(uuid.New().String(), "orders")

	created, err := r.Create(ctx, n)
	require.NoError(t, err)
	got, err := r.Get(ctx, n.ProjectID, created.ID)
	require.NoError(t, err)

	require.Equal(t, created.ID, got.ID)
	require.Equal(t, "orders", got.Name)
	require.Equal(t, "PENDING", got.State)
	require.Equal(t, int64(86400), got.RetentionSeconds)
	require.Equal(t, int64(1<<20), got.MaxBytes)
	require.Equal(t, int64(1<<10), got.MaxMsgBytes)
	require.False(t, got.CreatedAt.IsZero())
}

func TestTopicRepository_GetOfOtherProjectIsNotFound(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	created := mustCreateTopic(t, r, newTopic(uuid.New().String(), "orders"))

	_, err := r.Get(ctx, uuid.New().String(), created.ID)

	require.ErrorIs(t, err, pubsubrepo.ErrNotFound)
}

func TestTopicRepository_CreateRejectsDuplicateNameInProject(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	mustCreateTopic(t, r, newTopic(project, "orders"))

	_, err := r.Create(ctx, newTopic(project, "orders"))
	require.ErrorIs(t, err, pubsubrepo.ErrNameTaken)

	// 別Projectなら同名でよい。
	_, err = r.Create(ctx, newTopic(uuid.New().String(), "orders"))
	require.NoError(t, err)
}

func TestTopicRepository_NameIsReusableOnlyAfterDeleted(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	topic := mustCreateTopic(t, r, newTopic(project, "orders"))

	require.NoError(t, r.MarkDeleting(ctx, project, topic.ID))
	_, err := r.Create(ctx, newTopic(project, "orders"))
	require.ErrorIs(t, err, pubsubrepo.ErrNameTaken, "DELETING still owns the Stream in NATS")

	ok, err := r.TransitionState(ctx, topic.ID, "DELETING", "DELETED")
	require.NoError(t, err)
	require.True(t, ok)
	_, err = r.Create(ctx, newTopic(project, "orders"))
	require.NoError(t, err)
}

func TestTopicRepository_DeletedTopicIsNotFoundAndNotCounted(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	topic := mustCreateTopic(t, r, newTopic(project, "orders"))
	mustCreateTopic(t, r, newTopic(project, "events"))
	require.NoError(t, r.MarkDeleting(ctx, project, topic.ID))
	_, err := r.TransitionState(ctx, topic.ID, "DELETING", "DELETED")
	require.NoError(t, err)

	_, getErr := r.Get(ctx, project, topic.ID)
	count, countErr := r.CountLive(ctx, project)

	require.ErrorIs(t, getErr, pubsubrepo.ErrNotFound)
	require.NoError(t, countErr)
	require.Equal(t, 1, count)
}

func TestTopicRepository_DeletingTopicIsStillGettableButNotActive(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	topic := mustCreateTopic(t, r, newTopic(project, "orders"))

	require.NoError(t, r.MarkDeleting(ctx, project, topic.ID))
	got, err := r.Get(ctx, project, topic.ID)

	require.NoError(t, err)
	require.Equal(t, "DELETING", got.State)
}

func TestTopicRepository_MarkDeletingOfUnknownTopicIsNotFound(t *testing.T) {
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))

	err := r.MarkDeleting(context.Background(), uuid.New().String(), uuid.New().String())

	require.ErrorIs(t, err, pubsubrepo.ErrNotFound)
}

func TestTopicRepository_TransitionStateOnlyFromExpectedState(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	topic := mustCreateTopic(t, r, newTopic(uuid.New().String(), "orders"))

	moved, err := r.TransitionState(ctx, topic.ID, "ACTIVE", "DELETING")
	require.NoError(t, err)
	require.False(t, moved, "topic is PENDING, not ACTIVE")

	moved, err = r.TransitionState(ctx, topic.ID, "PENDING", "ACTIVE")
	require.NoError(t, err)
	require.True(t, moved)
}

func TestTopicRepository_ListPagesByIDAndScopesToProject(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	for _, name := range []string{"a", "b", "c"} {
		mustCreateTopic(t, r, newTopic(project, name))
	}
	mustCreateTopic(t, r, newTopic(uuid.New().String(), "other-project"))

	first, token, err := r.List(ctx, project, "", 2, "")
	require.NoError(t, err)
	require.Len(t, first, 2)
	require.NotEmpty(t, token)
	second, token2, err := r.List(ctx, project, "", 2, token)
	require.NoError(t, err)

	require.Len(t, second, 1)
	require.Empty(t, token2)
	seen := map[string]bool{}
	for _, topic := range append(first, second...) {
		require.Equal(t, project, topic.ProjectID)
		seen[topic.Name] = true
	}
	require.Equal(t, map[string]bool{"a": true, "b": true, "c": true}, seen)
}

func TestTopicRepository_LeaseDueReturnsPendingTopicOnlyOnce(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	created := mustCreateTopic(t, r, newTopic(uuid.New().String(), "orders"))

	first, err := r.LeaseDue(ctx, 10, time.Minute)
	require.NoError(t, err)
	second, err := r.LeaseDue(ctx, 10, time.Minute)
	require.NoError(t, err)

	require.Len(t, first, 1)
	require.Equal(t, created.ID, first[0].ID)
	require.Empty(t, second, "a leased row must not be handed to another worker")
}

func TestTopicRepository_LeaseDueIncludesDeletingAndRespectsLimit(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	doomed := mustCreateTopic(t, r, newTopic(project, "doomed"))
	mustCreateTopic(t, r, newTopic(project, "other"))
	require.NoError(t, r.MarkDeleting(ctx, project, doomed.ID))

	leased, err := r.LeaseDue(ctx, 1, time.Minute)

	require.NoError(t, err)
	require.Len(t, leased, 1)
}

func TestTopicRepository_LeaseDueNeverHandsOneRowToTwoWorkers(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	for i := range 20 {
		mustCreateTopic(t, r, newTopic(project, fmt.Sprintf("topic-%d", i)))
	}

	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			got, err := r.LeaseDue(ctx, 20, time.Minute)
			assert.NoError(t, err)
			mu.Lock()
			defer mu.Unlock()
			for _, topic := range got {
				seen[topic.ID]++
			}
		})
	}
	wg.Wait()

	require.Len(t, seen, 20)
	for id, n := range seen {
		require.Equal(t, 1, n, "topic %s leased %d times", id, n)
	}
}

func TestTopicRepository_ConvergedActivatesPendingAndSchedulesResync(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	created := mustCreateTopic(t, r, newTopic(project, "orders"))

	moved, err := r.Converged(ctx, created.ID, "PENDING", time.Hour)
	require.NoError(t, err)
	got, err := r.Get(ctx, project, created.ID)
	require.NoError(t, err)
	due, err := r.LeaseDue(ctx, 10, time.Minute)
	require.NoError(t, err)

	require.True(t, moved)
	require.Equal(t, "ACTIVE", got.State)
	require.Empty(t, due, "an ACTIVE topic is re-verified only after the resync interval")
	require.WithinDuration(t, time.Now().Add(time.Hour), got.NextAttemptAt, time.Minute)
}

func TestTopicRepository_ConvergedFinishesDeletion(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	created := mustCreateTopic(t, r, newTopic(project, "orders"))
	require.NoError(t, r.MarkDeleting(ctx, project, created.ID))

	moved, err := r.Converged(ctx, created.ID, "DELETING", time.Hour)
	require.NoError(t, err)
	_, getErr := r.Get(ctx, project, created.ID)

	require.True(t, moved)
	require.ErrorIs(t, getErr, pubsubrepo.ErrNotFound)
}

func TestTopicRepository_ConvergedIgnoresStaleObservation(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	created := mustCreateTopic(t, r, newTopic(project, "orders"))
	_, err := r.Converged(ctx, created.ID, "PENDING", time.Hour)
	require.NoError(t, err)
	require.NoError(t, r.MarkDeleting(ctx, project, created.ID))

	moved, err := r.Converged(ctx, created.ID, "ACTIVE", time.Hour)

	require.NoError(t, err)
	require.False(t, moved, "a Topic deleted mid-reconcile must stay DELETING so its Stream is removed")
}

func TestTopicRepository_RecordFailureBacksOffExponentially(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	created := mustCreateTopic(t, r, newTopic(project, "orders"))

	require.NoError(t, r.RecordFailure(ctx, created.ID, "nats down"))
	afterOne, err := r.Get(ctx, project, created.ID)
	require.NoError(t, err)
	require.NoError(t, r.RecordFailure(ctx, created.ID, "nats still down"))
	afterTwo, err := r.Get(ctx, project, created.ID)
	require.NoError(t, err)

	require.Equal(t, "nats down", afterOne.FailureReason)
	require.Equal(t, 1, afterOne.FailureCount)
	require.Equal(t, 2, afterTwo.FailureCount)
	require.Equal(t, "PENDING", afterTwo.State)
	require.WithinDuration(t, time.Now().Add(pubsubrepo.FailureBackoffBase), afterOne.NextAttemptAt, 5*time.Second)
	require.WithinDuration(t, time.Now().Add(2*pubsubrepo.FailureBackoffBase), afterTwo.NextAttemptAt, 5*time.Second)
}

func TestTopicRepository_RecordFailureBackoffIsCapped(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	created := mustCreateTopic(t, r, newTopic(project, "orders"))

	for range 20 {
		require.NoError(t, r.RecordFailure(ctx, created.ID, "down"))
	}
	got, err := r.Get(ctx, project, created.ID)

	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(pubsubrepo.FailureBackoffMax), got.NextAttemptAt, 5*time.Second)
}

func TestTopicRepository_ConvergedClearsFailureState(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	created := mustCreateTopic(t, r, newTopic(project, "orders"))
	require.NoError(t, r.RecordFailure(ctx, created.ID, "nats down"))

	_, err := r.Converged(ctx, created.ID, "PENDING", time.Hour)
	require.NoError(t, err)
	got, err := r.Get(ctx, project, created.ID)

	require.NoError(t, err)
	require.Empty(t, got.FailureReason)
	require.Zero(t, got.FailureCount)
}

func TestTopicRepository_CountByStateGroupsAllRows(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	mustCreateTopic(t, r, newTopic(project, "a"))
	b := mustCreateTopic(t, r, newTopic(project, "b"))
	mustCreateTopic(t, r, newTopic(uuid.New().String(), "c"))
	require.NoError(t, r.MarkDeleting(ctx, project, b.ID))

	got, err := r.CountByState(ctx)

	require.NoError(t, err)
	require.Equal(t, map[string]int{"PENDING": 2, "DELETING": 1}, got)
}

func TestTopicRepository_ListByNameReturnsOnlyThatTopic(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	mustCreateTopic(t, r, newTopic(project, "orders"))
	want := mustCreateTopic(t, r, newTopic(project, "invoices"))

	// Act
	got, _, err := r.List(ctx, project, "invoices", 10, "")
	none, _, noneErr := r.List(ctx, project, "missing", 10, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, want.ID, got[0].ID)
	require.NoError(t, noneErr)
	require.Empty(t, none)
}

func TestTopicRepository_UpdateChangesLimitsAndTheEtagSource(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	created := mustCreateTopic(t, r, newTopic(uuid.New().String(), "orders"))

	// Act
	updated, err := r.Update(ctx, created.ProjectID, created.ID, created.UpdatedAt, pubsubrepo.TopicUpdate{
		RetentionSeconds: 3600, MaxBytes: 2 << 20, MaxMsgBytes: 2 << 10,
	})

	// Assert
	require.NoError(t, err)
	require.Equal(t, int64(3600), updated.RetentionSeconds)
	require.Equal(t, int64(2<<20), updated.MaxBytes)
	require.Equal(t, int64(2<<10), updated.MaxMsgBytes)
	require.True(t, updated.UpdatedAt.After(created.UpdatedAt))
	require.Equal(t, created.Name, updated.Name)
}

func TestTopicRepository_UpdateWithStaleUpdatedAtIsRefused(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	created := mustCreateTopic(t, r, newTopic(uuid.New().String(), "orders"))
	limits := pubsubrepo.TopicUpdate{RetentionSeconds: 3600, MaxBytes: 1 << 20, MaxMsgBytes: 1 << 10}
	_, err := r.Update(ctx, created.ProjectID, created.ID, created.UpdatedAt, limits)
	require.NoError(t, err)

	// Act: a second writer still holds the original updated_at.
	_, err = r.Update(ctx, created.ProjectID, created.ID, created.UpdatedAt, limits)

	// Assert
	require.ErrorIs(t, err, pubsubrepo.ErrStale)
}

func TestTopicRepository_ConvergenceDoesNotChangeTheEtagSource(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	created := mustCreateTopic(t, r, newTopic(uuid.New().String(), "orders"))

	// Act
	moved, err := r.TransitionState(ctx, created.ID, "PENDING", "ACTIVE")
	require.NoError(t, err)
	require.True(t, moved)
	require.NoError(t, r.RecordFailure(ctx, created.ID, "boom"))
	got, err := r.Get(ctx, created.ProjectID, created.ID)

	// Assert
	require.NoError(t, err)
	require.Equal(t, created.UpdatedAt, got.UpdatedAt)
}

func TestTopicRepository_UpdateSchedulesReconvergence(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	created := mustCreateTopic(t, r, newTopic(uuid.New().String(), "orders"))
	_, err := r.TransitionState(ctx, created.ID, "PENDING", "ACTIVE")
	require.NoError(t, err)
	leased, err := r.LeaseDue(ctx, 10, time.Hour)
	require.NoError(t, err)
	require.Len(t, leased, 1)
	ok, err := r.Converged(ctx, created.ID, "ACTIVE", time.Hour)
	require.NoError(t, err)
	require.True(t, ok)
	again, err := r.LeaseDue(ctx, 10, time.Hour)
	require.NoError(t, err)
	require.Empty(t, again, "a converged topic waits for the resync interval")
	current, err := r.Get(ctx, created.ProjectID, created.ID)
	require.NoError(t, err)

	// Act
	_, err = r.Update(ctx, created.ProjectID, created.ID, current.UpdatedAt, pubsubrepo.TopicUpdate{
		RetentionSeconds: 60, MaxBytes: 1 << 20, MaxMsgBytes: 1 << 10,
	})
	due, leaseErr := r.LeaseDue(ctx, 10, time.Hour)

	// Assert
	require.NoError(t, err)
	require.NoError(t, leaseErr)
	require.Len(t, due, 1)
	require.Equal(t, int64(60), due[0].RetentionSeconds)
}

func TestTopicRepository_UpdateOfDeletingOrUnknownTopicFails(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	created := mustCreateTopic(t, r, newTopic(uuid.New().String(), "orders"))
	require.NoError(t, r.MarkDeleting(ctx, created.ProjectID, created.ID))
	deleting, err := r.Get(ctx, created.ProjectID, created.ID)
	require.NoError(t, err)
	limits := pubsubrepo.TopicUpdate{RetentionSeconds: 60, MaxBytes: 1 << 20, MaxMsgBytes: 1 << 10}

	// Act
	_, deletingErr := r.Update(ctx, created.ProjectID, created.ID, deleting.UpdatedAt, limits)
	_, unknownErr := r.Update(ctx, created.ProjectID, uuid.New().String(), time.Now(), limits)

	// Assert
	require.ErrorIs(t, deletingErr, pubsubrepo.ErrNotActive)
	require.ErrorIs(t, unknownErr, pubsubrepo.ErrNotFound)
}
