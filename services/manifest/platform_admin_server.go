package manifest

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"github.com/lon9/minerva/db/manifestrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
	"github.com/lon9/minerva/proto/paas/manifest/v1/manifestv1connect"
)

// CommonTemplateStore keeps the common templates; none of it reaches the
// templates of a Project.
type CommonTemplateStore interface {
	CreateCommon(ctx context.Context, in manifestrepo.NewTemplate, limit int) (manifestrepo.Template, error)
	AddCommonVersion(ctx context.Context, templateID, createdBy string, c manifestrepo.VersionContent, limit int) (manifestrepo.Version, error)
	GetCommon(ctx context.Context, templateID string) (manifestrepo.Template, error)
	GetCommonVersion(ctx context.Context, templateID string, number int32) (manifestrepo.Version, error)
	ListCommon(ctx context.Context, afterID string, limit int) ([]manifestrepo.Template, error)
	DeleteCommon(ctx context.Context, templateID string) error
}

// Audit actions on common templates, filed under the platform's Project.
const (
	auditCommonCreate     = "manifest.commontemplates.create"
	auditCommonVersionAdd = "manifest.commontemplateversions.create"
	auditCommonDelete     = "manifest.commontemplates.delete"

	// platformScopeProjectID mirrors services/project.InternalProjectID.
	platformScopeProjectID = "00000000-0000-0000-0000-000000000000"
)

// PlatformAdminServer implements ManifestPlatformAdminService on the internal
// listener: Platform Operators register the common templates (ADR-0179
// decision 5).
type PlatformAdminServer struct {
	templates CommonTemplateStore
	// core shares the validation and error mapping of the tenant Server.
	core *Server
}

var _ manifestv1connect.ManifestPlatformAdminServiceHandler = (*PlatformAdminServer)(nil)

// PlatformOption configures optional PlatformAdminServer collaborators.
type PlatformOption func(*PlatformAdminServer)

// WithPlatformAuditRecorder records changes to common templates.
func WithPlatformAuditRecorder(r auditlog.Recorder) PlatformOption {
	return func(s *PlatformAdminServer) {
		if r != nil {
			s.core.audit = r
		}
	}
}

// NewPlatformAdminServer wires the server.
func NewPlatformAdminServer(templates CommonTemplateStore, limits Limits, opts ...PlatformOption) *PlatformAdminServer {
	s := &PlatformAdminServer{
		templates: templates,
		core:      &Server{limits: limits, logger: slog.Default(), audit: auditlog.Discard},
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *PlatformAdminServer) record(ctx context.Context, action, templateID string) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	s.core.audit.Record(ctx, auditlog.Event{
		ProjectID: platformScopeProjectID, ActorType: auditlog.ActorOperator, ActorID: c.Principal.ID, Action: action,
		ResourceType: auditTemplate, ResourceID: templateID, Outcome: auditlog.OutcomeSuccess,
		Metadata: auditlog.MetadataWithClientID("", c.ClientID),
	})
}

// commonView names the operator who made it, which tenants are not told.
func commonView(t manifestrepo.Template) *manifestv1.Template {
	out := templateProto(t)
	out.Scope = manifestv1.TemplateScope_TEMPLATE_SCOPE_COMMON
	return out
}

// CreateCommonTemplate registers a manifest as version 1 of a common template.
func (s *PlatformAdminServer) CreateCommonTemplate(ctx context.Context, req *manifestv1.CreateCommonTemplateRequest) (*manifestv1.Template, error) {
	if err := caller.RequireOperatorFromContext(ctx); err != nil {
		return nil, err
	}
	c, err := caller.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	if err := validHeader(req.GetName(), req.GetDescription()); err != nil {
		return nil, err
	}
	content, err := s.core.content(req.GetParameters(), req.GetManifest())
	if err != nil {
		return nil, err
	}
	t, err := s.templates.CreateCommon(ctx, manifestrepo.NewTemplate{
		ID: uuid.NewString(), Name: req.GetName(), Description: req.GetDescription(), CreatedBy: c.Principal.ID, Version: content,
	}, s.core.limits.MaxTemplates)
	if err != nil {
		return nil, s.core.storeError(ctx, err)
	}
	s.record(ctx, auditCommonCreate, t.ID)
	return commonView(t), nil
}

// AddCommonTemplateVersion adds an immutable version.
func (s *PlatformAdminServer) AddCommonTemplateVersion(ctx context.Context, req *manifestv1.AddCommonTemplateVersionRequest) (*manifestv1.TemplateVersion, error) {
	if err := caller.RequireOperatorFromContext(ctx); err != nil {
		return nil, err
	}
	c, err := caller.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	if err := validID("template_id", req.GetTemplateId()); err != nil {
		return nil, err
	}
	content, err := s.core.content(req.GetParameters(), req.GetManifest())
	if err != nil {
		return nil, err
	}
	v, err := s.templates.AddCommonVersion(ctx, req.GetTemplateId(), c.Principal.ID, content, s.core.limits.MaxTemplateVersions)
	if err != nil {
		return nil, s.core.storeError(ctx, err)
	}
	s.record(ctx, auditCommonVersionAdd, req.GetTemplateId())
	return s.core.versionProto(ctx, v)
}

// ListCommonTemplates lists the common templates.
func (s *PlatformAdminServer) ListCommonTemplates(ctx context.Context, req *manifestv1.ListCommonTemplatesRequest) (*manifestv1.ListCommonTemplatesResponse, error) {
	if err := caller.RequireOperatorFromContext(ctx); err != nil {
		return nil, err
	}
	size, err := pageOf(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	items, err := s.templates.ListCommon(ctx, req.GetPageToken(), size+1)
	if err != nil {
		return nil, s.core.storeError(ctx, err)
	}
	resp := &manifestv1.ListCommonTemplatesResponse{}
	if len(items) > size {
		items = items[:size]
		resp.NextPageToken = items[size-1].ID
	}
	for _, t := range items {
		resp.Templates = append(resp.Templates, commonView(t))
	}
	return resp, nil
}

// GetCommonTemplate returns a common template with one of its versions.
func (s *PlatformAdminServer) GetCommonTemplate(ctx context.Context, req *manifestv1.GetCommonTemplateRequest) (*manifestv1.GetTemplateResponse, error) {
	if err := caller.RequireOperatorFromContext(ctx); err != nil {
		return nil, err
	}
	if err := validID("template_id", req.GetTemplateId()); err != nil {
		return nil, err
	}
	t, err := s.templates.GetCommon(ctx, req.GetTemplateId())
	if err != nil {
		return nil, s.core.storeError(ctx, err)
	}
	v, err := s.templates.GetCommonVersion(ctx, req.GetTemplateId(), req.GetVersion())
	if err != nil {
		return nil, s.core.storeError(ctx, err)
	}
	version, err := s.core.versionProto(ctx, v)
	if err != nil {
		return nil, err
	}
	return &manifestv1.GetTemplateResponse{Template: commonView(t), Version: version}, nil
}

// DeleteCommonTemplate removes a common template. What was made from it stays.
func (s *PlatformAdminServer) DeleteCommonTemplate(ctx context.Context, req *manifestv1.DeleteCommonTemplateRequest) (*manifestv1.DeleteCommonTemplateResponse, error) {
	if err := caller.RequireOperatorFromContext(ctx); err != nil {
		return nil, err
	}
	if err := validID("template_id", req.GetTemplateId()); err != nil {
		return nil, err
	}
	if err := s.templates.DeleteCommon(ctx, req.GetTemplateId()); err != nil {
		return nil, s.core.storeError(ctx, err)
	}
	s.record(ctx, auditCommonDelete, req.GetTemplateId())
	return &manifestv1.DeleteCommonTemplateResponse{}, nil
}
