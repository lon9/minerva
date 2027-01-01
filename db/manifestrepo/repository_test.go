package manifestrepo_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/manifest/dbtest"
	"github.com/lon9/minerva/db/manifestrepo"
)

var ctx = context.Background()

func newTemplate(projectID, name string) manifestrepo.NewTemplate {
	return manifestrepo.NewTemplate{
		ID: "tpl-" + uuid.NewString(), ProjectID: projectID, Name: name, Description: "d", CreatedBy: "u1",
		Version: manifestrepo.VersionContent{Parameters: []byte(`[]`), Manifest: "v1"},
	}
}

func content(m string) manifestrepo.VersionContent {
	return manifestrepo.VersionContent{Parameters: []byte(`[{"name":"a"}]`), Manifest: m}
}

func TestRepository(t *testing.T) {
	r := manifestrepo.New(dbtest.NewPostgres(t))
	project, other := uuid.NewString(), uuid.NewString()

	in := newTemplate(project, "web")
	created, err := r.Create(ctx, in, 2)
	require.NoError(t, err)
	assert.Equal(t, int32(1), created.LatestVersion)

	t.Run("a name is used once per Project", func(t *testing.T) {
		_, err := r.Create(ctx, newTemplate(project, "web"), 2)
		assert.ErrorIs(t, err, manifestrepo.ErrNameTaken)
		_, err = r.Create(ctx, newTemplate(other, "web"), 2)
		assert.NoError(t, err)
	})

	t.Run("another Project's template is not found", func(t *testing.T) {
		_, err := r.GetVisible(ctx, other, "", in.ID)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
		_, err = r.GetVisibleVersion(ctx, other, "", in.ID, 1)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
		_, err = r.AddVersion(ctx, other, in.ID, "u1", content("x"), 9)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
		assert.ErrorIs(t, r.Delete(ctx, other, in.ID), manifestrepo.ErrNotFound)
	})

	t.Run("versions are added and never changed", func(t *testing.T) {
		v, err := r.AddVersion(ctx, project, in.ID, "u2", content("v2"), 2)
		require.NoError(t, err)
		assert.Equal(t, int32(2), v.Number)
		first, err := r.GetVisibleVersion(ctx, project, "", in.ID, 1)
		require.NoError(t, err)
		assert.Equal(t, "v1", first.Manifest)
		latest, err := r.GetVisibleVersion(ctx, project, "", in.ID, 0)
		require.NoError(t, err)
		assert.Equal(t, int32(2), latest.Number)
		assert.JSONEq(t, `[{"name":"a"}]`, string(latest.Parameters))
		_, err = r.AddVersion(ctx, project, in.ID, "u2", content("v3"), 2)
		assert.ErrorIs(t, err, manifestrepo.ErrTooManyVersions)
		_, err = r.GetVisibleVersion(ctx, project, "", in.ID, 7)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
	})

	t.Run("the Project has a limit", func(t *testing.T) {
		_, err := r.Create(ctx, newTemplate(project, "second"), 2)
		require.NoError(t, err)
		_, err = r.Create(ctx, newTemplate(project, "third"), 2)
		assert.ErrorIs(t, err, manifestrepo.ErrTooManyTemplates)
	})

	t.Run("lists one Project in pages", func(t *testing.T) {
		first, err := r.ListVisible(ctx, project, "", "", 1)
		require.NoError(t, err)
		require.Len(t, first, 1)
		rest, err := r.ListVisible(ctx, project, "", first[0].ID, 10)
		require.NoError(t, err)
		require.Len(t, rest, 1)
		assert.NotEqual(t, first[0].ID, rest[0].ID)
	})

	t.Run("removing a template removes its versions", func(t *testing.T) {
		require.NoError(t, r.Delete(ctx, project, in.ID))
		_, err := r.GetVisibleVersion(ctx, project, "", in.ID, 1)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
	})

	t.Run("a deleted Project keeps nothing and takes nothing new", func(t *testing.T) {
		require.NoError(t, r.DeleteProject(ctx, project))
		require.NoError(t, r.DeleteProject(ctx, project))
		left, err := r.ListVisible(ctx, project, "", "", 10)
		require.NoError(t, err)
		assert.Empty(t, left)
		_, err = r.Create(ctx, newTemplate(project, "late"), 2)
		assert.ErrorIs(t, err, manifestrepo.ErrProjectDeleted)
		others, err := r.ListVisible(ctx, other, "", "", 10)
		require.NoError(t, err)
		assert.Len(t, others, 1)
	})
}

func TestRepository_BoundsWhatAProjectStores(t *testing.T) {
	r := manifestrepo.New(dbtest.NewPostgres(t), manifestrepo.WithMaxProjectBytes(100))
	project := uuid.NewString()
	in := newTemplate(project, "web")
	_, err := r.Create(ctx, in, 9)
	require.NoError(t, err)

	_, err = r.AddVersion(ctx, project, in.ID, "u1", content(strings.Repeat("x", 100)), 9)
	assert.ErrorIs(t, err, manifestrepo.ErrProjectFull)

	big := newTemplate(project, "big")
	big.Version = content(strings.Repeat("x", 100))
	_, err = r.Create(ctx, big, 9)
	assert.ErrorIs(t, err, manifestrepo.ErrProjectFull)

	require.NoError(t, r.Delete(ctx, project, in.ID))
}
