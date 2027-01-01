package secret_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestService_PurgeTask_DeletesOnlyTheTasksSecrets(t *testing.T) {
	ctx, project := context.Background(), uuid.NewString()
	svc := newService(t, newMemStore())
	owned, err := svc.Create(ctx, project, "owned", "", nil, "t1")
	require.NoError(t, err)
	kept, err := svc.Create(ctx, project, "kept", "", nil, "")
	require.NoError(t, err)

	remaining, err := svc.PurgeTask(ctx, project, "t1")

	require.NoError(t, err)
	require.Zero(t, remaining)
	for id, deleted := range map[string]bool{owned.ID: true, kept.ID: false} {
		got, err := svc.Get(ctx, project, id)
		require.NoError(t, err)
		require.Equal(t, deleted, got.DeleteTime != nil)
	}
}
