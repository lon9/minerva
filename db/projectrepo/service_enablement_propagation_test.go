package projectrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func TestServiceEnablementRepository_APropagationMarkCoversOnlyWhatIAMHasApplied(t *testing.T) {
	ctx := context.Background()
	const userID = "0b7c2f0e-6f2b-4c55-9a0e-2b1f8f6f6a11"
	pool := dbtest.NewPostgres(t)
	proj, err := projectrepo.NewProjectRepository(pool).Create(ctx, "my-app", "user-1", "org-1")
	require.NoError(t, err)
	repo := projectrepo.NewServiceEnablementRepository(pool)

	first, err := repo.Create(ctx, proj.ID, "pubsub", userID) // version 1
	require.NoError(t, err)
	require.Nil(t, first.PropagatedAt)
	_, err = repo.Create(ctx, proj.ID, "build", userID) // version 2
	require.NoError(t, err)

	pending, err := repo.ListPendingPropagation(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, []string{proj.ID}, pending)

	// IAM has applied version 1: only the row version 1 created is stamped.
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	require.NoError(t, repo.MarkPropagated(ctx, proj.ID, 1, at))
	rows, err := repo.ListByProject(ctx, proj.ID)
	require.NoError(t, err)
	require.Equal(t, "build", rows[0].ServiceName)
	require.Nil(t, rows[0].PropagatedAt)
	require.True(t, rows[1].PropagatedAt.Equal(at))

	// A later mark leaves an earlier stamp alone.
	require.NoError(t, repo.MarkPropagated(ctx, proj.ID, 2, at.Add(time.Hour)))
	rows, err = repo.ListByProject(ctx, proj.ID)
	require.NoError(t, err)
	require.True(t, rows[0].PropagatedAt.Equal(at.Add(time.Hour)))
	require.True(t, rows[1].PropagatedAt.Equal(at))

	pending, err = repo.ListPendingPropagation(ctx, 10)
	require.NoError(t, err)
	require.Empty(t, pending)

	// Disabled and enabled again, the service waits for the new version.
	require.NoError(t, repo.Delete(ctx, proj.ID, "pubsub"))
	again, err := repo.Create(ctx, proj.ID, "pubsub", userID)
	require.NoError(t, err)
	require.Nil(t, again.PropagatedAt)
}
