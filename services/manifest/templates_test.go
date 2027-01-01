package manifest_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lon9/minerva/db/manifestrepo"
	"github.com/lon9/minerva/pkg/connecttest"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/manifest"
)

const otherProject = "22222222-2222-4222-8222-222222222222"

// memStore is a TemplateStore and a CommonTemplateStore with the repository's
// rules; a common template has no ProjectID.
type memStore struct {
	mu           sync.Mutex
	items        []manifestrepo.Template
	versions     map[string][]manifestrepo.VersionContent
	publications map[string]manifestrepo.Publication
	deleted      []string
	onCreate     func() // runs while a Create is in flight
}

func newStore() *memStore {
	return &memStore{versions: map[string][]manifestrepo.VersionContent{}, publications: map[string]manifestrepo.Publication{}}
}

// find returns a template the scope owns: a Project, or "" for common ones.
func (s *memStore) find(projectID, id string) (int, error) {
	i := slices.IndexFunc(s.items, func(t manifestrepo.Template) bool { return t.ProjectID == projectID && t.ID == id })
	if i < 0 {
		return 0, manifestrepo.ErrNotFound
	}
	return i, nil
}

func (s *memStore) published(t manifestrepo.Template) manifestrepo.Template {
	if p, ok := s.publications[t.ID]; ok {
		t.PublishedVersion, t.PublishedOrganizationID = p.Version, p.OrganizationID
	}
	return t
}

func (s *memStore) reads(projectID, organizationID string, t manifestrepo.Template) bool {
	p, ok := s.publications[t.ID]
	return t.ProjectID == projectID || t.ProjectID == "" || (ok && organizationID != "" && p.OrganizationID == organizationID)
}

func (s *memStore) Create(_ context.Context, in manifestrepo.NewTemplate, limit int) (manifestrepo.Template, error) {
	if s.onCreate != nil {
		s.onCreate()
	}
	return s.create(in, limit)
}

func (s *memStore) CreateCommon(_ context.Context, in manifestrepo.NewTemplate, limit int) (manifestrepo.Template, error) {
	in.ProjectID = ""
	return s.create(in, limit)
}

func (s *memStore) create(in manifestrepo.NewTemplate, limit int) (manifestrepo.Template, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, t := range s.items {
		if t.ProjectID == in.ProjectID {
			count++
			if t.Name == in.Name {
				return manifestrepo.Template{}, manifestrepo.ErrNameTaken
			}
		}
	}
	if count >= limit {
		return manifestrepo.Template{}, manifestrepo.ErrTooManyTemplates
	}
	t := manifestrepo.Template{ID: in.ID, ProjectID: in.ProjectID, Name: in.Name, Description: in.Description, LatestVersion: 1, CreatedBy: in.CreatedBy,
		CreateTime: time.Unix(1, 0), UpdateTime: time.Unix(1, 0)}
	s.items = append(s.items, t)
	s.versions[in.ID] = []manifestrepo.VersionContent{in.Version}
	return t, nil
}

func (s *memStore) AddVersion(_ context.Context, projectID, id, by string, c manifestrepo.VersionContent, limit int) (manifestrepo.Version, error) {
	return s.addVersion(projectID, id, by, c, limit)
}

func (s *memStore) AddCommonVersion(_ context.Context, id, by string, c manifestrepo.VersionContent, limit int) (manifestrepo.Version, error) {
	return s.addVersion("", id, by, c, limit)
}

func (s *memStore) addVersion(projectID, id, by string, c manifestrepo.VersionContent, limit int) (manifestrepo.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.find(projectID, id)
	if err != nil {
		return manifestrepo.Version{}, err
	}
	if len(s.versions[id]) >= limit {
		return manifestrepo.Version{}, manifestrepo.ErrTooManyVersions
	}
	s.versions[id] = append(s.versions[id], c)
	s.items[i].LatestVersion++
	s.items[i].UpdateTime = s.items[i].UpdateTime.Add(time.Hour)
	return manifestrepo.Version{TemplateID: id, Number: s.items[i].LatestVersion, VersionContent: c, CreatedBy: by}, nil
}

func (s *memStore) GetVisible(_ context.Context, projectID, organizationID, id string) (manifestrepo.Template, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.items {
		if t.ID == id && s.reads(projectID, organizationID, t) {
			return s.published(t), nil
		}
	}
	return manifestrepo.Template{}, manifestrepo.ErrNotFound
}

func (s *memStore) GetCommon(_ context.Context, id string) (manifestrepo.Template, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.find("", id)
	if err != nil {
		return manifestrepo.Template{}, err
	}
	return s.items[i], nil
}

func (s *memStore) GetVisibleVersion(_ context.Context, projectID, organizationID, id string, n int32) (manifestrepo.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.items {
		if t.ID != id || !s.reads(projectID, organizationID, t) {
			continue
		}
		if t.ProjectID != projectID && t.ProjectID != "" {
			p := s.publications[id]
			if n != 0 && n != p.Version {
				return manifestrepo.Version{}, manifestrepo.ErrNotFound
			}
			n = p.Version
		}
		return s.version(t, n)
	}
	return manifestrepo.Version{}, manifestrepo.ErrNotFound
}

func (s *memStore) GetCommonVersion(_ context.Context, id string, n int32) (manifestrepo.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.find("", id)
	if err != nil {
		return manifestrepo.Version{}, err
	}
	return s.version(s.items[i], n)
}

func (s *memStore) version(t manifestrepo.Template, n int32) (manifestrepo.Version, error) {
	if n == 0 {
		n = t.LatestVersion
	}
	if n < 1 || int(n) > len(s.versions[t.ID]) {
		return manifestrepo.Version{}, manifestrepo.ErrNotFound
	}
	return manifestrepo.Version{TemplateID: t.ID, Number: n, VersionContent: s.versions[t.ID][n-1], CreatedBy: t.CreatedBy}, nil
}

func (s *memStore) ListVisible(_ context.Context, projectID, organizationID, after string, limit int) ([]manifestrepo.Template, error) {
	return s.list(after, limit, func(t manifestrepo.Template) bool { return s.reads(projectID, organizationID, t) })
}

func (s *memStore) ListCommon(_ context.Context, after string, limit int) ([]manifestrepo.Template, error) {
	return s.list(after, limit, func(t manifestrepo.Template) bool { return t.ProjectID == "" })
}

func (s *memStore) list(after string, limit int, keep func(manifestrepo.Template) bool) ([]manifestrepo.Template, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []manifestrepo.Template
	for _, t := range s.items {
		if t.ID > after && keep(t) {
			out = append(out, s.published(t))
		}
	}
	slices.SortFunc(out, func(a, b manifestrepo.Template) int { return strings.Compare(a.ID, b.ID) })
	return out[:min(limit, len(out))], nil
}

func (s *memStore) Publish(_ context.Context, p manifestrepo.Publication) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.find(p.ProjectID, p.TemplateID); err != nil {
		return err
	}
	if p.Version < 1 || int(p.Version) > len(s.versions[p.TemplateID]) {
		return manifestrepo.ErrNotFound
	}
	s.publications[p.TemplateID] = p
	return nil
}

func (s *memStore) Unpublish(_ context.Context, projectID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.find(projectID, id); err != nil {
		return err
	}
	if _, ok := s.publications[id]; !ok {
		return manifestrepo.ErrNotFound
	}
	delete(s.publications, id)
	return nil
}

func (s *memStore) Delete(_ context.Context, projectID, id string) error {
	return s.remove(projectID, id)
}

func (s *memStore) DeleteCommon(_ context.Context, id string) error { return s.remove("", id) }

func (s *memStore) remove(projectID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.find(projectID, id)
	if err != nil {
		return err
	}
	s.items = slices.Delete(s.items, i, i+1)
	delete(s.publications, id)
	return nil
}

func (s *memStore) DeleteProject(_ context.Context, projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleted = append(s.deleted, projectID)
	s.items = slices.DeleteFunc(s.items, func(t manifestrepo.Template) bool { return t.ProjectID == projectID })
	return nil
}

const topicTemplate = `apiVersion: minerva.dev/v1
kind: Topic
metadata: {name: "${name}"}
spec: {}
`

func createRequest() *manifestv1.CreateTemplateRequest {
	return &manifestv1.CreateTemplateRequest{
		ProjectId: testProject, Name: "events", Description: "a topic", Manifest: topicTemplate,
		Parameters: []*manifestv1.TemplateParameter{{Name: "name", Type: manifestv1.ParameterType_PARAMETER_TYPE_STRING, DefaultValue: proto.String("orders")}},
	}
}

func (h *harness) register(t *testing.T) string {
	t.Helper()
	out, err := h.client.CreateTemplate(userCtx(), createRequest())
	require.NoError(t, err)
	return out.GetTemplateId()
}

func fromTemplate(id string, values map[string]string) *manifestv1.PlanManifestRequest {
	return &manifestv1.PlanManifestRequest{ProjectId: testProject, Template: &manifestv1.TemplateSource{TemplateId: id, Version: 1, Parameters: values}}
}

func TestTemplatePermissions(t *testing.T) {
	id := uuid.NewString()
	calls := map[string]func(h *harness) error{
		"manifest.templates.create": func(h *harness) error { _, err := h.client.CreateTemplate(userCtx(), createRequest()); return err },
		"manifest.templates.read": func(h *harness) error {
			_, err := h.client.ListTemplates(userCtx(), &manifestv1.ListTemplatesRequest{ProjectId: testProject})
			return err
		},
		"manifest.templates.delete": func(h *harness) error {
			_, err := h.client.DeleteTemplate(userCtx(), &manifestv1.DeleteTemplateRequest{ProjectId: testProject, TemplateId: id})
			return err
		},
	}
	for key, call := range calls {
		t.Run(key, func(t *testing.T) {
			h := newHarness(t, manifest.DefaultLimits)
			h.authz.denied = []string{key}

			assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(call(h)))
			assert.Empty(t, h.store.items)
		})
	}

	t.Run("applying a template also needs to read it", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)
		tpl := h.register(t)
		h.authz.denied = []string{"manifest.templates.read"}

		_, err := h.client.PlanManifest(userCtx(), fromTemplate(tpl, nil))

		assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
		assert.Empty(t, h.plane.tokens)
	})
}

func TestTemplates(t *testing.T) {
	h := newHarness(t, manifest.DefaultLimits)
	tpl := h.register(t)

	t.Run("a taken name and a broken template are refused", func(t *testing.T) {
		_, err := h.client.CreateTemplate(userCtx(), createRequest())
		assert.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(err))
		bad := createRequest()
		bad.Name, bad.Manifest = "other", "metadata: {project: x}\n"
		_, err = h.client.CreateTemplate(userCtx(), bad)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		bad = createRequest()
		bad.Name = "Bad Name"
		_, err = h.client.CreateTemplate(userCtx(), bad)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	})

	t.Run("is read back with its parameters", func(t *testing.T) {
		got, err := h.client.GetTemplate(userCtx(), &manifestv1.GetTemplateRequest{ProjectId: testProject, TemplateId: tpl})
		require.NoError(t, err)
		assert.Equal(t, "events", got.GetTemplate().GetName())
		assert.Equal(t, topicTemplate, got.GetVersion().GetManifest())
		require.Len(t, got.GetVersion().GetParameters(), 1)
		assert.Equal(t, "orders", got.GetVersion().GetParameters()[0].GetDefaultValue())
		list, err := h.client.ListTemplates(userCtx(), &manifestv1.ListTemplatesRequest{ProjectId: testProject})
		require.NoError(t, err)
		assert.Len(t, list.GetTemplates(), 1)
	})

	t.Run("another Project cannot reach it", func(t *testing.T) {
		_, err := h.client.GetTemplate(userCtx(), &manifestv1.GetTemplateRequest{ProjectId: otherProject, TemplateId: tpl})
		assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
		req := fromTemplate(tpl, nil)
		req.ProjectId = otherProject
		_, err = h.client.PlanManifest(userCtx(), req)
		assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	})

	t.Run("plans the expanded manifest and applies it with its own marker", func(t *testing.T) {
		planned, err := h.client.PlanManifest(userCtx(), fromTemplate(tpl, map[string]string{"name": "invoices"}))
		require.NoError(t, err)
		require.Len(t, planned.GetEntries(), 1)
		assert.Equal(t, "invoices", planned.GetEntries()[0].GetName())
		assert.Contains(t, planned.GetExpandedManifest(), "invoices")

		stream, err := h.client.ApplyManifest(userCtx(), &manifestv1.ApplyManifestRequest{
			ProjectId: testProject, PlanHash: planned.GetPlanHash(), Template: fromTemplate(tpl, map[string]string{"name": "invoices"}).GetTemplate(),
		})
		require.NoError(t, err)
		for {
			if _, err := stream.Receive(); err != nil {
				break
			}
		}
		require.NoError(t, stream.Close())
		assert.Equal(t, []string{"create Topic/invoices"}, h.plane.written())
		assert.Contains(t, h.plane.live["Topic/invoices"].(interface{ GetLabels() map[string]string }).GetLabels(), "paas.dev/managed-by")
		assert.Equal(t, "template-"+tpl, h.plane.live["Topic/invoices"].(interface{ GetLabels() map[string]string }).GetLabels()["paas.dev/managed-by"])
	})

	t.Run("needs exactly one of manifest and template", func(t *testing.T) {
		both := fromTemplate(tpl, nil)
		both.Manifest = topicYAML
		for _, req := range []*manifestv1.PlanManifestRequest{both, {ProjectId: testProject}} {
			_, err := h.client.PlanManifest(userCtx(), req)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		}
	})

	t.Run("a new version does not change the earlier one", func(t *testing.T) {
		v, err := h.client.AddTemplateVersion(userCtx(), &manifestv1.AddTemplateVersionRequest{
			ProjectId: testProject, TemplateId: tpl, Manifest: strings.Replace(topicTemplate, "${name}", "fixed", 1),
		})
		require.NoError(t, err)
		assert.EqualValues(t, 2, v.GetVersion())
		old, err := h.client.PlanManifest(userCtx(), fromTemplate(tpl, nil))
		require.NoError(t, err)
		assert.Equal(t, "orders", old.GetEntries()[0].GetName())
	})

	t.Run("is deleted", func(t *testing.T) {
		_, err := h.client.DeleteTemplate(userCtx(), &manifestv1.DeleteTemplateRequest{ProjectId: testProject, TemplateId: tpl})
		require.NoError(t, err)
		_, err = h.client.PlanManifest(userCtx(), fromTemplate(tpl, nil))
		assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	})

	assert.Equal(t, []string{"manifest.templates.create", "manifest.templateversions.create", "manifest.templates.delete"}, h.audit.actions())
	for _, e := range h.audit.events {
		assert.NotContains(t, e.Metadata, "apiVersion", "a manifest is not audit data")
	}
}

func TestOnProjectDeleted(t *testing.T) {
	store := newStore()
	srv := manifest.NewServiceOperatorServer(store)
	_, err := store.Create(context.Background(), manifestrepo.NewTemplate{ID: "a", ProjectID: testProject, Name: "a"}, 10)
	require.NoError(t, err)

	t.Run("refuses a tenant", func(t *testing.T) {
		h := trusted()
		h.Del(forwardauth.HeaderPrincipalTrustedSystemService)
		_, err := srv.OnProjectDeleted(connecttest.Context(t, h), &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: testProject})
		assert.Error(t, err)
		assert.Empty(t, store.deleted)
	})

	t.Run("removes the Project's templates, repeatedly", func(t *testing.T) {
		for range 2 {
			resp, err := srv.OnProjectDeleted(connecttest.Context(t, trusted()), &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: testProject})
			require.NoError(t, err)
			assert.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE, resp.GetStatus())
		}
		assert.Empty(t, store.items)
	})

	t.Run("needs a Project id", func(t *testing.T) {
		_, err := srv.OnProjectDeleted(connecttest.Context(t, trusted()), &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "x"})
		assert.Error(t, err)
	})
}

func TestTemplateWritesAreBounded(t *testing.T) {
	limits := manifest.DefaultLimits
	limits.MaxConcurrentPerCaller = 1
	h := newHarness(t, limits)
	entered, release := make(chan struct{}), make(chan struct{})
	h.store.onCreate = func() {
		entered <- struct{}{}
		<-release
	}
	done := make(chan error, 1)
	go func() {
		_, err := h.client.CreateTemplate(userCtx(), createRequest())
		done <- err
	}()
	<-entered

	_, err := h.client.AddTemplateVersion(userCtx(), &manifestv1.AddTemplateVersionRequest{
		ProjectId: testProject, TemplateId: uuid.NewString(), Manifest: topicTemplate,
	})

	assert.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	close(release)
	require.NoError(t, <-done)
}

func TestCreateTemplateRefusesNUL(t *testing.T) {
	for name, change := range map[string]func(r *manifestv1.CreateTemplateRequest){
		"description":           func(r *manifestv1.CreateTemplateRequest) { r.Description = "a\x00" },
		"parameter description": func(r *manifestv1.CreateTemplateRequest) { r.Parameters[0].Description = "a\x00" },
		"default":               func(r *manifestv1.CreateTemplateRequest) { r.Parameters[0].DefaultValue = proto.String("a\x00") },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, manifest.DefaultLimits)
			req := createRequest()
			change(req)

			_, err := h.client.CreateTemplate(userCtx(), req)

			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		})
	}
}

// Registering refuses a body that could never apply (ADR-0179 decision 3).
func TestCreateTemplateChecksTheManifest(t *testing.T) {
	stringParam := func(def *string) []*manifestv1.TemplateParameter {
		return []*manifestv1.TemplateParameter{{Name: "name", Type: manifestv1.ParameterType_PARAMETER_TYPE_STRING, DefaultValue: def}}
	}
	create := func(body string, def *string) error {
		req := createRequest()
		req.Manifest, req.Parameters = body, stringParam(def)
		_, err := newHarness(t, manifest.DefaultLimits).client.CreateTemplate(userCtx(), req)
		return err
	}

	t.Run("refuses an unknown field even when a value is still missing", func(t *testing.T) {
		err := create(topicTemplate+"refs: {}\nsepc: {}\n", nil)

		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Contains(t, err.Error(), "sepc")
	})

	t.Run("accepts a missing value where only the value decides", func(t *testing.T) {
		require.NoError(t, create(topicTemplate, nil))
	})

	t.Run("validates the values too when every parameter has a default", func(t *testing.T) {
		err := create(topicTemplate, proto.String("Not A Name"))

		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Contains(t, err.Error(), "metadata.name")
	})
}
