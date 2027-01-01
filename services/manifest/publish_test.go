package manifest_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/manifestrepo"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
	"github.com/lon9/minerva/services/manifest"
)

const (
	orgA = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	orgB = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
)

// fakeOrgs answers which Organization a Project belongs to and what a principal
// is in it.
type fakeOrgs struct {
	projects  map[string]string
	roles     map[string]string // organization + "/" + principal
	lookupErr error
	roleErr   error
	closing   map[string]bool
	stateErr  error
}

func newOrgs() *fakeOrgs {
	return &fakeOrgs{
		projects: map[string]string{testProject: orgA, otherProject: orgA},
		roles:    map[string]string{orgA + "/user-1": "owner", orgA + "/user-2": "member"},
	}
}

func (o *fakeOrgs) OrganizationOf(_ context.Context, projectID string) (string, error) {
	return o.projects[projectID], o.lookupErr
}

func (o *fakeOrgs) Closing(_ context.Context, projectID string) (bool, error) {
	return o.closing[projectID], o.stateErr
}

func (o *fakeOrgs) Role(_ context.Context, organizationID, principalID string) (string, error) {
	return o.roles[organizationID+"/"+principalID], o.roleErr
}

func memberCtx() context.Context {
	return callAsPrincipal(context.Background(), "user-2", jwt(10*60*1e9))
}

func (h *harness) publish(ctx context.Context, id string, version int32) (*manifestv1.Template, error) {
	return h.client.PublishTemplate(ctx, &manifestv1.PublishTemplateRequest{ProjectId: testProject, TemplateId: id, Version: version})
}

func (h *harness) get(projectID, id string, version int32) (*manifestv1.GetTemplateResponse, error) {
	return h.client.GetTemplate(userCtx(), &manifestv1.GetTemplateRequest{ProjectId: projectID, TemplateId: id, Version: version})
}

func (h *harness) unpublish(ctx context.Context, id string) error {
	_, err := h.client.UnpublishTemplate(ctx, &manifestv1.UnpublishTemplateRequest{ProjectId: testProject, TemplateId: id})
	return err
}

func code(err error) connect.Code { return connect.CodeOf(err) }

func TestPublishTemplate_OnlyAnOrganizationOwner(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(h *harness)
		ctx     func() context.Context
		want    connect.Code
	}{
		{"a member", func(*harness) {}, memberCtx, connect.CodePermissionDenied},
		{"an owner who may not read templates there", func(h *harness) { h.authz.denied = []string{"manifest.templates.read"} }, userCtx, connect.CodePermissionDenied},
		{"membership cannot be checked", func(h *harness) { h.orgs.roleErr = errors.New("down") }, userCtx, connect.CodeUnavailable},
		{"the Organization cannot be found out", func(h *harness) { h.orgs.lookupErr = errors.New("down") }, userCtx, connect.CodeUnavailable},
		{"a Project being deleted", func(h *harness) { h.orgs.closing = map[string]bool{testProject: true} }, userCtx, connect.CodeFailedPrecondition},
		{"the Project's state cannot be checked", func(h *harness) { h.orgs.stateErr = errors.New("down") }, userCtx, connect.CodeUnavailable},
		{"a Project with no Organization", func(h *harness) { h.orgs.projects = nil }, userCtx, connect.CodeFailedPrecondition},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, manifest.DefaultLimits)
			id := h.register(t)
			c.arrange(h)

			_, err := h.publish(c.ctx(), id, 1)

			assert.Equal(t, c.want, code(err), "%v", err)
			assert.Empty(t, h.store.publications)
		})
	}
}

func TestPublishTemplate(t *testing.T) {
	h := newHarness(t, manifest.DefaultLimits)
	id := h.register(t)

	_, err := h.publish(userCtx(), id, 0)
	assert.Equal(t, connect.CodeInvalidArgument, code(err), "there is no latest to publish")
	_, err = h.publish(userCtx(), id, 9)
	assert.Equal(t, connect.CodeNotFound, code(err))

	out, err := h.publish(userCtx(), id, 1)

	require.NoError(t, err)
	assert.Equal(t, int32(1), out.GetPublishedVersion())
	assert.Equal(t, manifestv1.TemplateScope_TEMPLATE_SCOPE_PROJECT, out.GetScope())
	assert.Contains(t, h.audit.actions(), "manifest.templates.publish")
}

func TestPublishedTemplate_SeenFromAnotherProject(t *testing.T) {
	h := newHarness(t, manifest.DefaultLimits)
	id := h.register(t)
	_, err := h.publish(userCtx(), id, 1)
	require.NoError(t, err)
	_, err = h.client.AddTemplateVersion(userCtx(), &manifestv1.AddTemplateVersionRequest{
		ProjectId: testProject, TemplateId: id, Manifest: strings.Replace(topicTemplate, "${name}", "changed", 1),
	})
	require.NoError(t, err)
	planAt := func(version int32) error {
		_, err := h.client.PlanManifest(userCtx(), &manifestv1.PlanManifestRequest{
			ProjectId: otherProject, Template: &manifestv1.TemplateSource{TemplateId: id, Version: version},
		})
		return err
	}

	t.Run("lists it with the published version", func(t *testing.T) {
		list, err := h.client.ListTemplates(userCtx(), &manifestv1.ListTemplatesRequest{ProjectId: otherProject})
		require.NoError(t, err)
		require.Len(t, list.GetTemplates(), 1)
		got := list.GetTemplates()[0]
		assert.Equal(t, manifestv1.TemplateScope_TEMPLATE_SCOPE_ORGANIZATION, got.GetScope())
		assert.Equal(t, int32(1), got.GetLatestVersion())
		assert.Equal(t, testProject, got.GetProjectId())
		assert.Empty(t, got.GetCreatedBy())
		assert.Equal(t, got.GetCreateTime().AsTime(), got.GetUpdateTime().AsTime(), "it would tell when an unpublished version was added")
	})

	t.Run("reads the published version and no other", func(t *testing.T) {
		got, err := h.get(otherProject, id, 0)
		require.NoError(t, err)
		assert.Equal(t, int32(1), got.GetVersion().GetVersion())
		assert.Empty(t, got.GetVersion().GetCreatedBy())
		_, err = h.get(otherProject, id, 2)
		assert.Equal(t, connect.CodeNotFound, code(err))
		require.NoError(t, planAt(1))
		assert.Equal(t, connect.CodeNotFound, code(planAt(2)))
	})

	t.Run("cannot change it", func(t *testing.T) {
		_, err := h.client.AddTemplateVersion(userCtx(), &manifestv1.AddTemplateVersionRequest{ProjectId: otherProject, TemplateId: id, Manifest: topicTemplate, Parameters: createRequest().GetParameters()})
		assert.Equal(t, connect.CodeNotFound, code(err))
		_, err = h.client.DeleteTemplate(userCtx(), &manifestv1.DeleteTemplateRequest{ProjectId: otherProject, TemplateId: id})
		assert.Equal(t, connect.CodeNotFound, code(err))
		_, err = h.client.PublishTemplate(userCtx(), &manifestv1.PublishTemplateRequest{ProjectId: otherProject, TemplateId: id, Version: 1})
		assert.Equal(t, connect.CodeNotFound, code(err))
		_, err = h.client.UnpublishTemplate(userCtx(), &manifestv1.UnpublishTemplateRequest{ProjectId: otherProject, TemplateId: id})
		assert.Equal(t, connect.CodeNotFound, code(err))
		assert.Len(t, h.store.publications, 1)
	})

	t.Run("another Organization does not see it", func(t *testing.T) {
		h.orgs.projects[otherProject] = orgB
		defer func() { h.orgs.projects[otherProject] = orgA }()
		list, err := h.client.ListTemplates(userCtx(), &manifestv1.ListTemplatesRequest{ProjectId: otherProject})
		require.NoError(t, err)
		assert.Empty(t, list.GetTemplates())
		_, err = h.get(otherProject, id, 1)
		assert.Equal(t, connect.CodeNotFound, code(err))
		assert.Equal(t, connect.CodeNotFound, code(planAt(1)))
	})

	t.Run("an unknown Organization refuses, and leaves the owner's own", func(t *testing.T) {
		h.orgs.lookupErr = errors.New("down")
		defer func() { h.orgs.lookupErr = nil }()
		_, err := h.get(otherProject, id, 1)
		assert.Equal(t, connect.CodeUnavailable, code(err))
		_, err = h.get(testProject, id, 1)
		assert.NoError(t, err)
	})

	t.Run("withdrawn, it can no longer be applied", func(t *testing.T) {
		planned, err := h.client.PlanManifest(userCtx(), &manifestv1.PlanManifestRequest{
			ProjectId: otherProject, Template: &manifestv1.TemplateSource{TemplateId: id, Version: 1},
		})
		require.NoError(t, err)
		require.NoError(t, h.unpublish(userCtx(), id))

		stream, err := h.client.ApplyManifest(userCtx(), &manifestv1.ApplyManifestRequest{
			ProjectId: otherProject, PlanHash: planned.GetPlanHash(), Template: &manifestv1.TemplateSource{TemplateId: id, Version: 1},
		})
		require.NoError(t, err)
		for err == nil {
			_, err = stream.Receive()
		}

		assert.Equal(t, connect.CodeNotFound, code(err))
		assert.Empty(t, h.plane.written())
	})
}

func TestUnpublishTemplate(t *testing.T) {
	cases := []struct {
		name   string
		denied []string
		ctx    func() context.Context
		want   connect.Code
	}{
		{"an owner without the right to delete", []string{"manifest.templates.delete"}, userCtx, 0},
		{"who may delete templates there", nil, memberCtx, 0},
		{"neither", []string{"manifest.templates.delete"}, memberCtx, connect.CodePermissionDenied},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, manifest.DefaultLimits)
			id := h.register(t)
			_, err := h.publish(userCtx(), id, 1)
			require.NoError(t, err)
			h.authz.denied = c.denied

			err = h.unpublish(c.ctx(), id)

			if c.want == 0 {
				require.NoError(t, err)
				assert.Empty(t, h.store.publications)
				assert.Contains(t, h.audit.actions(), "manifest.templates.unpublish")
				assert.NotContains(t, h.audit.actions(), "manifest.templates.delete", "an allowed call is not a denial")
				return
			}
			assert.Equal(t, c.want, code(err))
			assert.Len(t, h.store.publications, 1)
		})
	}
}

func TestCommonTemplate_UsedByAProject(t *testing.T) {
	h := newHarness(t, manifest.DefaultLimits)
	id := uuid.NewString()
	_, err := h.store.CreateCommon(context.Background(), manifestrepo.NewTemplate{
		ID: id, Name: "events", CreatedBy: "operator-1",
		Version: manifestrepo.VersionContent{Parameters: []byte(`[]`), Manifest: strings.Replace(topicTemplate, "${name}", "orders", 1)},
	}, 10)
	require.NoError(t, err)

	got, err := h.get(testProject, id, 0)
	require.NoError(t, err)
	assert.Equal(t, manifestv1.TemplateScope_TEMPLATE_SCOPE_COMMON, got.GetTemplate().GetScope())
	assert.Empty(t, got.GetTemplate().GetProjectId())
	assert.Empty(t, got.GetTemplate().GetCreatedBy(), "the operator is not named to tenants")

	planned, err := h.client.PlanManifest(userCtx(), fromTemplate(id, nil))
	require.NoError(t, err)
	assert.Len(t, planned.GetEntries(), 1)

	_, err = h.client.DeleteTemplate(userCtx(), &manifestv1.DeleteTemplateRequest{ProjectId: testProject, TemplateId: id})
	assert.Equal(t, connect.CodeNotFound, code(err))
	_, err = h.client.AddTemplateVersion(userCtx(), &manifestv1.AddTemplateVersionRequest{ProjectId: testProject, TemplateId: id, Manifest: topicTemplate, Parameters: createRequest().GetParameters()})
	assert.Equal(t, connect.CodeNotFound, code(err))
	_, err = h.publish(userCtx(), id, 1)
	assert.Equal(t, connect.CodeNotFound, code(err))
}
