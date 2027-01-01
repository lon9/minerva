package projectrepo_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/managedlabel"
)

func newEnvironmentFixture(t *testing.T) (*projectrepo.EnvironmentRepository, string) {
	t.Helper()
	pool := dbtest.NewPostgres(t)
	proj, err := projectrepo.NewProjectRepository(pool).Create(context.Background(), "my-app", "user-1", "org-1")
	require.NoError(t, err)
	return projectrepo.NewEnvironmentRepository(pool), proj.ID
}

func TestEnvironmentRepository_CreatePersistsLabels(t *testing.T) {
	// Arrange
	ctx := context.Background()
	environments, projectID := newEnvironmentFixture(t)
	labels := map[string]string{managedlabel.Key: "prod-stack"}

	// Act
	created, err := environments.Create(ctx, projectID, "staging", labels)

	// Assert
	require.NoError(t, err)
	require.Equal(t, labels, created.Labels)
	got, err := environments.Get(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, labels, got.Labels)
	listed, err := environments.ListByProject(ctx, projectID, "")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, labels, listed[0].Labels)
}

func TestEnvironmentRepository_CreateWithoutLabelsStoresAnEmptySet(t *testing.T) {
	ctx := context.Background()
	environments, projectID := newEnvironmentFixture(t)

	created, err := environments.Create(ctx, projectID, "staging", nil)

	require.NoError(t, err)
	require.Empty(t, created.Labels)
	got, err := environments.Get(ctx, created.ID)
	require.NoError(t, err)
	require.Empty(t, got.Labels)
}

func TestEnvironmentRepository_UpdateReplacesLabelsAndAdvancesTheEtag(t *testing.T) {
	// Arrange
	ctx := context.Background()
	environments, projectID := newEnvironmentFixture(t)
	created, err := environments.Create(ctx, projectID, "staging", nil)
	require.NoError(t, err)
	labels := map[string]string{managedlabel.Key: "prod-stack"}

	// Act
	updated, err := environments.Update(ctx, created.ID, created.Name, labels, created.UpdatedAt)

	// Assert
	require.NoError(t, err)
	require.Equal(t, labels, updated.Labels)
	require.Equal(t, "staging", updated.Name)
	require.True(t, updated.UpdatedAt.After(created.UpdatedAt))
	got, err := environments.Get(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, labels, got.Labels)
}

func TestEnvironmentRepository_UpdateWithNoLabelsClearsThem(t *testing.T) {
	ctx := context.Background()
	environments, projectID := newEnvironmentFixture(t)
	created, err := environments.Create(ctx, projectID, "staging", map[string]string{managedlabel.Key: "m"})
	require.NoError(t, err)

	updated, err := environments.Update(ctx, created.ID, created.Name, nil, created.UpdatedAt)

	require.NoError(t, err)
	require.Empty(t, updated.Labels)
}

func TestEnvironmentRepository_UpdateWithAStaleEtagIsRefusedAndKeepsTheLabels(t *testing.T) {
	ctx := context.Background()
	environments, projectID := newEnvironmentFixture(t)
	created, err := environments.Create(ctx, projectID, "staging", nil)
	require.NoError(t, err)
	_, err = environments.Update(ctx, created.ID, "qa", nil, created.UpdatedAt)
	require.NoError(t, err)

	_, err = environments.Update(ctx, created.ID, "qa", map[string]string{managedlabel.Key: "m"}, created.UpdatedAt)

	require.ErrorIs(t, err, projectrepo.ErrStale)
	got, _ := environments.Get(ctx, created.ID)
	require.Empty(t, got.Labels)
}
