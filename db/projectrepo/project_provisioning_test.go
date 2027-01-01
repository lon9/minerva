package projectrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func TestProjectRepository_NewProjectIsProvisioningUntilMarkedProvisioned(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	created, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	require.NoError(t, err)
	require.True(t, created.Provisioning)

	// Act
	stuck, err := projects.ListProvisioning(ctx, time.Now().Add(time.Minute))
	require.NoError(t, err)
	require.NoError(t, projects.MarkProvisioned(ctx, created.ID))
	after, err := projects.ListProvisioning(ctx, time.Now().Add(time.Minute))
	require.NoError(t, err)

	// Assert
	require.Len(t, stuck, 1)
	require.Equal(t, created.ID, stuck[0].ID)
	require.Empty(t, after)
	got, err := projects.Get(ctx, created.ID)
	require.NoError(t, err)
	require.False(t, got.Provisioning)
}

func TestProjectRepository_ListProvisioningSkipsRowsYoungerThanTheCutoff(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	_, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	require.NoError(t, err)

	// Act
	got, err := projects.ListProvisioning(ctx, time.Now().Add(-time.Minute))

	// Assert
	require.NoError(t, err)
	require.Empty(t, got, "a Create still in flight must not be taken over")
}
