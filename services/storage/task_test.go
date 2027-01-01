package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/storage"
)

func TestService_PurgeTask_DeletesOnlyTheTasksBuckets(t *testing.T) {
	ctx := context.Background()
	svc := storage.NewService(newClient(t))
	_, err := svc.CreateBucket(ctx, testProject, "owned", "", nil, "t1")
	require.NoError(t, err)
	_, err = svc.CreateBucket(ctx, testProject, "kept", "", nil, "")
	require.NoError(t, err)

	remaining, err := svc.PurgeTask(ctx, testProject, "t1")

	require.NoError(t, err)
	require.Zero(t, remaining)
	for name, deleted := range map[string]bool{"owned": true, "kept": false} {
		b, err := svc.GetBucket(ctx, testProject, name)
		require.NoError(t, err)
		require.Equal(t, deleted, b.Spec.DeletionRequestedAt != nil, name)
	}
}
