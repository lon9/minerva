package routing

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestService_PurgeTask_ReleasesOnlyTheTasksDomains(t *testing.T) {
	f, ctx := newSvc(t), context.Background()
	owned := createInput("owned.example.com")
	owned.TaskID = "t1"
	ownedView, err := f.svc.CreateCustomDomain(ctx, owned)
	require.NoError(t, err)
	kept, err := f.svc.CreateCustomDomain(ctx, createInput("kept.example.com"))
	require.NoError(t, err)

	remaining, err := f.svc.PurgeTask(ctx, svcProject, "t1")

	require.NoError(t, err)
	require.Zero(t, remaining)
	require.Equal(t, string(StateReleased), f.store.rows[ownedView.ID].State)
	require.Equal(t, string(StatePendingDNS), f.store.rows[kept.ID].State)
}
