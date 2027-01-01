package manifestrepo_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/manifest/dbtest"
	"github.com/lon9/minerva/db/manifestrepo"
)

func ids(ts []manifestrepo.Template) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.ID)
	}
	return out
}

func TestCommonAndPublishedTemplates(t *testing.T) {
	r := manifestrepo.New(dbtest.NewPostgres(t))
	owner, reader := uuid.NewString(), uuid.NewString()
	org, otherOrg := uuid.NewString(), uuid.NewString()
	publish := func(projectID, id string, version int32) error {
		return r.Publish(ctx, manifestrepo.Publication{ProjectID: projectID, TemplateID: id, OrganizationID: org, Version: version, PublishedBy: "u1"})
	}

	shared := newTemplate(owner, "web")
	_, err := r.Create(ctx, shared, 9)
	require.NoError(t, err)
	_, err = r.AddVersion(ctx, owner, shared.ID, "u1", content("v2"), 9)
	require.NoError(t, err)

	common := newTemplate("", "web")
	_, err = r.CreateCommon(ctx, common, 9)
	require.NoError(t, err)

	t.Run("a common template is read by every Project", func(t *testing.T) {
		got, err := r.GetVisible(ctx, reader, "", common.ID)
		require.NoError(t, err)
		assert.Empty(t, got.ProjectID)
		v, err := r.GetVisibleVersion(ctx, reader, "", common.ID, 0)
		require.NoError(t, err)
		assert.Equal(t, int32(1), v.Number)
	})

	t.Run("a common name is used once, apart from Project names", func(t *testing.T) {
		_, err := r.CreateCommon(ctx, newTemplate("", "web"), 9)
		assert.ErrorIs(t, err, manifestrepo.ErrNameTaken)
		_, err = r.CreateCommon(ctx, newTemplate("", "second"), 1)
		assert.ErrorIs(t, err, manifestrepo.ErrTooManyTemplates)
	})

	t.Run("a Project cannot change a common template", func(t *testing.T) {
		_, err := r.AddVersion(ctx, reader, common.ID, "u1", content("x"), 9)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
		assert.ErrorIs(t, r.Delete(ctx, reader, common.ID), manifestrepo.ErrNotFound)
		assert.ErrorIs(t, publish(reader, common.ID, 1), manifestrepo.ErrNotFound)
	})

	t.Run("the common operations do not reach a Project template", func(t *testing.T) {
		_, err := r.AddCommonVersion(ctx, shared.ID, "op", content("x"), 9)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
		assert.ErrorIs(t, r.DeleteCommon(ctx, shared.ID), manifestrepo.ErrNotFound)
		_, err = r.GetCommon(ctx, shared.ID)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
		_, err = r.GetCommonVersion(ctx, shared.ID, 1)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
		list, err := r.ListCommon(ctx, "", 10)
		require.NoError(t, err)
		assert.Equal(t, []string{common.ID}, ids(list))
	})

	t.Run("an unpublished template is not read by the Organization", func(t *testing.T) {
		_, err := r.GetVisible(ctx, reader, org, shared.ID)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
	})

	t.Run("publishing a version that does not exist is refused", func(t *testing.T) {
		assert.ErrorIs(t, publish(owner, shared.ID, 7), manifestrepo.ErrNotFound)
	})

	require.NoError(t, publish(owner, shared.ID, 1))

	t.Run("only the published version is read from another Project of the Organization", func(t *testing.T) {
		got, err := r.GetVisible(ctx, reader, org, shared.ID)
		require.NoError(t, err)
		assert.Equal(t, int32(1), got.PublishedVersion)
		assert.Equal(t, org, got.PublishedOrganizationID)
		for _, n := range []int32{0, 1} {
			v, err := r.GetVisibleVersion(ctx, reader, org, shared.ID, n)
			require.NoError(t, err)
			assert.Equal(t, "v1", v.Manifest)
		}
		_, err = r.GetVisibleVersion(ctx, reader, org, shared.ID, 2)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
	})

	t.Run("the owning Project still reads every version", func(t *testing.T) {
		v, err := r.GetVisibleVersion(ctx, owner, org, shared.ID, 0)
		require.NoError(t, err)
		assert.Equal(t, int32(2), v.Number)
	})

	t.Run("another Organization does not read it", func(t *testing.T) {
		for _, o := range []string{otherOrg, ""} {
			_, err := r.GetVisible(ctx, reader, o, shared.ID)
			assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
			_, err = r.GetVisibleVersion(ctx, reader, o, shared.ID, 1)
			assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
		}
	})

	t.Run("lists own, published and common together in pages", func(t *testing.T) {
		own := newTemplate(reader, "mine")
		_, err := r.Create(ctx, own, 9)
		require.NoError(t, err)
		var seen []string
		after := ""
		for {
			page, err := r.ListVisible(ctx, reader, org, after, 1)
			require.NoError(t, err)
			if len(page) == 0 {
				break
			}
			seen = append(seen, page[0].ID)
			after = page[0].ID
		}
		assert.ElementsMatch(t, []string{shared.ID, common.ID, own.ID}, seen)
		outside, err := r.ListVisible(ctx, reader, otherOrg, "", 10)
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{common.ID, own.ID}, ids(outside))
	})

	t.Run("publishing again replaces the version", func(t *testing.T) {
		require.NoError(t, publish(owner, shared.ID, 2))
		_, err := r.GetVisibleVersion(ctx, reader, org, shared.ID, 1)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
		v, err := r.GetVisibleVersion(ctx, reader, org, shared.ID, 0)
		require.NoError(t, err)
		assert.Equal(t, int32(2), v.Number)
	})

	t.Run("withdrawing hides it", func(t *testing.T) {
		assert.ErrorIs(t, r.Unpublish(ctx, reader, shared.ID), manifestrepo.ErrNotFound)
		require.NoError(t, r.Unpublish(ctx, owner, shared.ID))
		_, err := r.GetVisible(ctx, reader, org, shared.ID)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
		assert.ErrorIs(t, r.Unpublish(ctx, owner, shared.ID), manifestrepo.ErrNotFound)
	})

	t.Run("deleting the Project removes its publications and keeps common ones", func(t *testing.T) {
		require.NoError(t, publish(owner, shared.ID, 1))
		require.NoError(t, r.DeleteProject(ctx, owner))
		_, err := r.GetVisible(ctx, reader, org, shared.ID)
		assert.ErrorIs(t, err, manifestrepo.ErrNotFound)
		_, err = r.GetVisible(ctx, reader, org, common.ID)
		assert.NoError(t, err)
	})

	t.Run("common versions are added and removed", func(t *testing.T) {
		v, err := r.AddCommonVersion(ctx, common.ID, "op", content("c2"), 2)
		require.NoError(t, err)
		assert.Equal(t, int32(2), v.Number)
		require.NoError(t, r.DeleteCommon(ctx, common.ID))
		assert.ErrorIs(t, r.DeleteCommon(ctx, common.ID), manifestrepo.ErrNotFound)
	})
}
