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

func TestRevocationRepository_AddIsIdempotentAndListedPerProject(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewRevocationRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()

	require.NoError(t, r.Add(ctx, project, "UONE"))
	require.NoError(t, r.Add(ctx, project, "UONE"))
	require.NoError(t, r.Add(ctx, project, "UTWO"))
	require.NoError(t, r.Add(ctx, uuid.New().String(), "UOTHER"))

	got, err := r.List(ctx, project)

	require.NoError(t, err)
	keys := make([]string, 0, len(got))
	for _, rev := range got {
		keys = append(keys, rev.UserPublicKey)
	}
	require.ElementsMatch(t, []string{"UONE", "UTWO"}, keys)
}

func TestRevocationRepository_DeleteRevokedBeforeDropsOnlyOldEntries(t *testing.T) {
	ctx := context.Background()
	r := pubsubrepo.NewRevocationRepository(dbtest.NewPostgres(t))
	project := uuid.New().String()
	require.NoError(t, r.Add(ctx, project, "UOLD"))
	time.Sleep(20 * time.Millisecond)
	cutoff := time.Now()
	time.Sleep(20 * time.Millisecond)
	require.NoError(t, r.Add(ctx, project, "UNEW"))

	deleted, err := r.DeleteRevokedBefore(ctx, cutoff)

	require.NoError(t, err)
	require.Equal(t, 1, deleted)
	got, err := r.List(ctx, project)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "UNEW", got[0].UserPublicKey)
}
