package pubsubrepo_test

import (
	"context"
	"sync"
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/pubsub/dbtest"
	"github.com/lon9/minerva/db/pubsubrepo"
)

const gib = int64(1) << 30

func cappedTopic(project, name string, maxBytes, maxTotal int64) pubsubrepo.NewTopic {
	return pubsubrepo.NewTopic{
		ProjectID: project, Name: name, RetentionSeconds: 3600, MaxBytes: maxBytes, MaxMsgBytes: 1 << 20,
		MaxTotalBytes: maxTotal,
	}
}

func TestTopicRepository_CreateRefusesBytesBeyondTheProjectTotal(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	_, err := r.Create(ctx, cappedTopic(project, "first", gib, 2*gib))
	require.NoError(t, err)
	_, err = r.Create(ctx, cappedTopic(project, "second", gib, 2*gib))
	require.NoError(t, err, "exactly the total still fits")

	_, err = r.Create(ctx, cappedTopic(project, "third", 1, 2*gib))

	require.ErrorIs(t, err, pubsubrepo.ErrStorageExceeded)
	n, err := r.CountLive(ctx, project)
	require.NoError(t, err)
	require.Equal(t, 2, n, "the refused Topic must not be stored")
	_, err = r.Create(ctx, cappedTopic(uuid.New().String(), "other", 2*gib, 2*gib))
	require.NoError(t, err, "the total is per Project")
}

func TestTopicRepository_CreateReportsATakenNameBeforeTheTotal(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	_, err := r.Create(ctx, cappedTopic(project, "orders", gib, gib))
	require.NoError(t, err)

	_, err = r.Create(ctx, cappedTopic(project, "orders", gib, gib))

	require.ErrorIs(t, err, pubsubrepo.ErrNameTaken)
}

func TestTopicRepository_ConcurrentCreatesCannotPassTheTotalTogether(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	const attempts = 8
	errs := make([]error, attempts)
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Go(func() {
			_, errs[i] = r.Create(ctx, cappedTopic(project, "t"+uuid.New().String()[:8], gib, 2*gib))
		})
	}
	wg.Wait()

	created := 0
	for _, err := range errs {
		if err == nil {
			created++
			continue
		}
		require.ErrorIs(t, err, pubsubrepo.ErrStorageExceeded)
	}
	require.Equal(t, 2, created)
}

func TestTopicRepository_UpdateRefusesGrowthBeyondTheProjectTotal(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewTopicRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	grown, err := r.Create(ctx, cappedTopic(project, "first", gib, 0))
	require.NoError(t, err)
	_, err = r.Create(ctx, cappedTopic(project, "second", gib, 0))
	require.NoError(t, err)
	update := pubsubrepo.TopicUpdate{
		RetentionSeconds: 3600, MaxBytes: 2 * gib, MaxMsgBytes: 1 << 20, MaxTotalBytes: 2 * gib,
	}

	_, err = r.Update(ctx, project, grown.ID, grown.UpdatedAt, update)

	require.ErrorIs(t, err, pubsubrepo.ErrStorageExceeded)
	unchanged, err := r.Get(ctx, project, grown.ID)
	require.NoError(t, err)
	require.Equal(t, gib, unchanged.MaxBytes)
	require.Equal(t, grown.UpdatedAt, unchanged.UpdatedAt, "a refused update must not move the etag")

	update.MaxTotalBytes = 3 * gib
	updated, err := r.Update(ctx, project, grown.ID, grown.UpdatedAt, update)
	require.NoError(t, err)
	require.Equal(t, 2*gib, updated.MaxBytes)
}
