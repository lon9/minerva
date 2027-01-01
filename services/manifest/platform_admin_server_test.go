package manifest_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
	"github.com/lon9/minerva/proto/paas/manifest/v1/manifestv1connect"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/manifest"
)

type platformHarness struct {
	client manifestv1connect.ManifestPlatformAdminServiceClient
	store  *memStore
	audit  *auditSpy
}

func newPlatformHarness(t *testing.T) *platformHarness {
	t.Helper()
	h := &platformHarness{store: newStore(), audit: &auditSpy{}}
	rpc := connect.NewServer(manifest.BindingInterceptor())
	manifestv1connect.RegisterManifestPlatformAdminServiceHandler(rpc,
		manifest.NewPlatformAdminServer(h.store, manifest.DefaultLimits, manifest.WithPlatformAuditRecorder(h.audit)))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc, manifest.HandlerOptions(manifest.DefaultLimits)...)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h.client = manifestv1connect.NewManifestPlatformAdminServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL)))
	return h
}

func principalCtx(principalType string, extra map[string]string) context.Context {
	ctx, info := connect.NewClientContext(context.Background())
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, "operator-1")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, principalType)
	for k, v := range extra {
		info.RequestHeader().Set(k, v)
	}
	return ctx
}

func operatorCtx() context.Context {
	return principalCtx("user", map[string]string{forwardauth.HeaderPrincipalOperator: "true"})
}

func commonRequest() *manifestv1.CreateCommonTemplateRequest {
	return &manifestv1.CreateCommonTemplateRequest{
		Name: "events", Description: "a topic", Manifest: topicTemplate,
		Parameters: []*manifestv1.TemplateParameter{{Name: "name", Type: manifestv1.ParameterType_PARAMETER_TYPE_STRING, DefaultValue: proto.String("orders")}},
	}
}

func platformCalls(h *platformHarness) map[string]func(ctx context.Context) error {
	id := uuid.NewString()
	return map[string]func(ctx context.Context) error{
		"create": func(ctx context.Context) error {
			_, err := h.client.CreateCommonTemplate(ctx, commonRequest())
			return err
		},
		"add version": func(ctx context.Context) error {
			_, err := h.client.AddCommonTemplateVersion(ctx, &manifestv1.AddCommonTemplateVersionRequest{TemplateId: id, Manifest: topicTemplate})
			return err
		},
		"list": func(ctx context.Context) error {
			_, err := h.client.ListCommonTemplates(ctx, &manifestv1.ListCommonTemplatesRequest{})
			return err
		},
		"get": func(ctx context.Context) error {
			_, err := h.client.GetCommonTemplate(ctx, &manifestv1.GetCommonTemplateRequest{TemplateId: id})
			return err
		},
		"delete": func(ctx context.Context) error {
			_, err := h.client.DeleteCommonTemplate(ctx, &manifestv1.DeleteCommonTemplateRequest{TemplateId: id})
			return err
		},
	}
}

func TestCommonTemplates_OnlyPlatformOperators(t *testing.T) {
	callers := map[string]context.Context{
		"a tenant user": principalCtx("user", nil),
		"a trusted system service": principalCtx("service_account", map[string]string{
			forwardauth.HeaderPrincipalTrustedSystemService: "true", forwardauth.HeaderPrincipalServiceName: "manifest",
		}),
		"platform automation": principalCtx("service_account", map[string]string{
			forwardauth.HeaderPrincipalTrustedSystemService: "true", forwardauth.HeaderPrincipalServiceGroup: caller.PlatformAutomation,
		}),
	}
	for who, ctx := range callers {
		t.Run(who, func(t *testing.T) {
			h := newPlatformHarness(t)
			for name, call := range platformCalls(h) {
				assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(call(ctx)), name)
			}
			assert.Empty(t, h.store.items)
		})
	}
}

func TestCommonTemplates(t *testing.T) {
	h := newPlatformHarness(t)

	created, err := h.client.CreateCommonTemplate(operatorCtx(), commonRequest())
	require.NoError(t, err)
	assert.Equal(t, manifestv1.TemplateScope_TEMPLATE_SCOPE_COMMON, created.GetScope())
	assert.Equal(t, "operator-1", created.GetCreatedBy())

	_, err = h.client.CreateCommonTemplate(operatorCtx(), commonRequest())
	assert.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(err))

	bad := commonRequest()
	bad.Name, bad.Manifest = "bad", "apiVersion: minerva.dev/v1\nkind: Topic\nmetadata: {name: a, project: shop}\nspec: {}\n"
	bad.Parameters = nil
	_, err = h.client.CreateCommonTemplate(operatorCtx(), bad)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "a template names no Project")

	v, err := h.client.AddCommonTemplateVersion(operatorCtx(), &manifestv1.AddCommonTemplateVersionRequest{
		TemplateId: created.GetTemplateId(), Manifest: topicTemplate, Parameters: commonRequest().GetParameters(),
	})
	require.NoError(t, err)
	assert.Equal(t, int32(2), v.GetVersion())

	got, err := h.client.GetCommonTemplate(operatorCtx(), &manifestv1.GetCommonTemplateRequest{TemplateId: created.GetTemplateId()})
	require.NoError(t, err)
	assert.Equal(t, int32(2), got.GetVersion().GetVersion())

	list, err := h.client.ListCommonTemplates(operatorCtx(), &manifestv1.ListCommonTemplatesRequest{})
	require.NoError(t, err)
	require.Len(t, list.GetTemplates(), 1)

	_, err = h.client.DeleteCommonTemplate(operatorCtx(), &manifestv1.DeleteCommonTemplateRequest{TemplateId: created.GetTemplateId()})
	require.NoError(t, err)

	assert.Equal(t, []string{"manifest.commontemplates.create", "manifest.commontemplateversions.create", "manifest.commontemplates.delete"}, h.audit.actions())
	for _, e := range h.audit.events {
		assert.Equal(t, auditlog.ActorOperator, e.ActorType)
		assert.Equal(t, "00000000-0000-0000-0000-000000000000", e.ProjectID)
	}
}
