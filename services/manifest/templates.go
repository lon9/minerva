package manifest

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/manifestrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
	engine "github.com/lon9/minerva/sdk/go/manifest"
	"github.com/lon9/minerva/services/manifest/template"
)

// TemplateStore keeps the templates of Projects; *manifestrepo.Repository is the
// real one. Changes take the owning Project, so they reach no other Project's
// template and no common one; reads take the reading Project and its
// Organization, "" for none.
type TemplateStore interface {
	Create(ctx context.Context, in manifestrepo.NewTemplate, limit int) (manifestrepo.Template, error)
	AddVersion(ctx context.Context, projectID, templateID, createdBy string, c manifestrepo.VersionContent, limit int) (manifestrepo.Version, error)
	GetVisible(ctx context.Context, projectID, organizationID, templateID string) (manifestrepo.Template, error)
	GetVisibleVersion(ctx context.Context, projectID, organizationID, templateID string, number int32) (manifestrepo.Version, error)
	ListVisible(ctx context.Context, projectID, organizationID, afterID string, limit int) ([]manifestrepo.Template, error)
	Publish(ctx context.Context, p manifestrepo.Publication) error
	Unpublish(ctx context.Context, projectID, templateID string) error
	Delete(ctx context.Context, projectID, templateID string) error
	DeleteProject(ctx context.Context, projectID string) error
}

// templateManagerPrefix marks what a template created (ADR-0179 decision 9).
const templateManagerPrefix = "template-"

// Audit actions. No event carries a manifest or a parameter value.
const (
	auditTemplateCreate = "manifest.templates.create"
	auditTemplateDelete = "manifest.templates.delete"
	auditVersionAdd     = "manifest.templateversions.create"
	auditTemplate       = "template"

	auditTemplatePublish   = "manifest.templates.publish"
	auditTemplateUnpublish = "manifest.templates.unpublish"
)

const (
	maxDescriptionLength = 1024
	defaultPageSize      = 50
	maxPageSize          = 100
)

var templateName = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

var parameterTypes = map[manifestv1.ParameterType]template.Type{
	manifestv1.ParameterType_PARAMETER_TYPE_STRING:  template.String,
	manifestv1.ParameterType_PARAMETER_TYPE_INTEGER: template.Integer,
	manifestv1.ParameterType_PARAMETER_TYPE_BOOLEAN: template.Boolean,
}

var errNoTemplates = connect.NewError(connect.CodeUnimplemented, "manifest: templates are not configured")

func invalid(format string, args ...any) error {
	return connect.Errorf(connect.CodeInvalidArgument, "manifest: "+format, args...)
}

func validID(field, id string) error {
	if _, err := uuid.Parse(id); err != nil {
		return invalid("%s must be a UUID", field)
	}
	return nil
}

// storeError turns a repository error into the RPC's.
func (s *Server) storeError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, manifestrepo.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, "manifest: no such template or version")
	case errors.Is(err, manifestrepo.ErrNameTaken):
		return connect.NewError(connect.CodeAlreadyExists, "manifest: the Project already has a template of that name")
	case errors.Is(err, manifestrepo.ErrTooManyTemplates), errors.Is(err, manifestrepo.ErrTooManyVersions),
		errors.Is(err, manifestrepo.ErrProjectFull):
		return connect.NewError(connect.CodeResourceExhausted, "manifest: the limit on templates, versions or their total size is reached")
	case errors.Is(err, manifestrepo.ErrProjectDeleted):
		return connect.NewError(connect.CodeFailedPrecondition, "manifest: the Project is being deleted")
	}
	s.logger.ErrorContext(ctx, "manifest: template store", "error", err)
	return connect.NewError(connect.CodeInternal, "manifest: the template could not be read or written")
}

// source is the manifest a request asks for: the one it carries, or the one its
// template expands to. It also returns the managed-by label of the run and, for
// a template, the expansion to show.
func (s *Server) source(ctx context.Context, req request) (manifestYAML, marker, expanded string, err error) {
	src := req.GetTemplate()
	if (src == nil) == (req.GetManifest() == "") {
		return "", "", "", invalid("give either a manifest or a template")
	}
	if src == nil {
		return req.GetManifest(), consoleManager, "", nil
	}
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTemplateRead); err != nil {
		return "", "", "", err
	}
	if s.templates == nil {
		return "", "", "", errNoTemplates
	}
	if err := validID("template_id", src.GetTemplateId()); err != nil {
		return "", "", "", err
	}
	_, organizationID, err := s.findTemplate(ctx, req.GetProjectId(), src.GetTemplateId())
	if err != nil {
		return "", "", "", err
	}
	v, err := s.templates.GetVisibleVersion(ctx, req.GetProjectId(), organizationID, src.GetTemplateId(), src.GetVersion())
	if err != nil {
		return "", "", "", s.storeError(ctx, err)
	}
	var params []template.Parameter
	if err := json.Unmarshal(v.Parameters, &params); err != nil {
		return "", "", "", s.storeError(ctx, err)
	}
	out, err := template.Expand(v.Manifest, params, src.GetParameters(), s.limits.MaxManifestBytes)
	if err != nil {
		return "", "", "", invalid("%s", err)
	}
	return out, templateManagerPrefix + src.GetTemplateId(), out, nil
}

// validHeader checks the name and description of a new template.
func validHeader(name, description string) error {
	if !templateName.MatchString(name) {
		return invalid("name must be lowercase letters, digits and hyphens, starting with a letter, at most 63 characters")
	}
	if hasNUL(description) {
		return invalid("description cannot hold a NUL character")
	}
	if utf8.RuneCountInString(description) > maxDescriptionLength {
		return invalid("description is at most %d characters", maxDescriptionLength)
	}
	return nil
}

// pageOf returns the page size to use, after checking the token.
func pageOf(pageSize int32, token string) (int, error) {
	if token != "" {
		if err := validID("page_token", token); err != nil {
			return 0, err
		}
	}
	if pageSize <= 0 {
		return defaultPageSize, nil
	}
	return min(int(pageSize), maxPageSize), nil
}

// hasNUL: Postgres refuses it in text and JSON.
func hasNUL(values ...string) bool {
	return slices.ContainsFunc(values, func(v string) bool { return strings.ContainsRune(v, 0) })
}

// checkTemplate refuses a template that could never apply. With a value still
// to be given only its structure can be judged; otherwise it is the manifest
// the template applies as by default.
func checkTemplate(manifestYAML string, params []template.Parameter, maxBytes int) error {
	expanded, complete, err := template.Check(manifestYAML, params, maxBytes)
	if err != nil {
		return err
	}
	if !complete {
		return engine.CheckStructure(strings.NewReader(expanded))
	}
	_, err = engine.Parse(strings.NewReader(expanded))
	return err
}

// content validates what a version is made of.
func (s *Server) content(params []*manifestv1.TemplateParameter, manifestYAML string) (manifestrepo.VersionContent, error) {
	none := manifestrepo.VersionContent{}
	if len(manifestYAML) > s.limits.MaxManifestBytes {
		return none, invalid("the manifest is larger than %d bytes", s.limits.MaxManifestBytes)
	}
	if len(params) > template.MaxParameters {
		return none, invalid("a template has at most %d parameters", template.MaxParameters)
	}
	out := make([]template.Parameter, 0, len(params))
	for _, p := range params {
		if hasNUL(p.GetDescription(), p.GetDefaultValue()) {
			return none, invalid("a parameter's description and default cannot hold a NUL character")
		}
		if utf8.RuneCountInString(p.GetDescription()) > maxDescriptionLength || len(p.GetDefaultValue()) > maxDescriptionLength {
			return none, invalid("a parameter's description and default are at most %d characters", maxDescriptionLength)
		}
		var def *string
		if p != nil {
			def = p.DefaultValue
		}
		out = append(out, template.Parameter{Name: p.GetName(), Type: parameterTypes[p.GetType()], Description: p.GetDescription(), Default: def})
	}
	if err := checkTemplate(manifestYAML, out, s.limits.MaxManifestBytes); err != nil {
		return none, invalid("%s", err)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return none, invalid("the parameters cannot be stored")
	}
	return manifestrepo.VersionContent{Parameters: encoded, Manifest: manifestYAML}, nil
}

func (s *Server) record(ctx context.Context, c caller.Caller, projectID, action, templateID string) {
	s.audit.Record(ctx, auditlog.Event{
		ProjectID: projectID, ActorType: auditcaller.ActorType(c), ActorID: c.Principal.ID, Action: action,
		ResourceType: auditTemplate, ResourceID: templateID, Outcome: auditlog.OutcomeSuccess,
		Metadata: auditlog.MetadataWithClientID("", c.ClientID),
	})
}

// templateRequest checks what every template RPC needs once the caller is
// authorised.
func (s *Server) templateRequest(ctx context.Context, projectID string) (caller.Caller, error) {
	if s.templates == nil {
		return caller.Caller{}, errNoTemplates
	}
	if err := validID("project_id", projectID); err != nil {
		return caller.Caller{}, err
	}
	return caller.FromContext(ctx)
}

// CreateTemplate registers a manifest as version 1 of a new template.
func (s *Server) CreateTemplate(ctx context.Context, req *manifestv1.CreateTemplateRequest) (*manifestv1.Template, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTemplateCreate); err != nil {
		return nil, err
	}
	c, err := s.templateRequest(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	if err := validHeader(req.GetName(), req.GetDescription()); err != nil {
		return nil, err
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	content, err := s.content(req.GetParameters(), req.GetManifest())
	if err != nil {
		return nil, err
	}
	t, err := s.templates.Create(ctx, manifestrepo.NewTemplate{
		ID: uuid.NewString(), ProjectID: req.GetProjectId(), Name: req.GetName(), Description: req.GetDescription(),
		CreatedBy: c.Principal.ID, Version: content,
	}, s.limits.MaxTemplates)
	if err != nil {
		return nil, s.storeError(ctx, err)
	}
	s.record(ctx, c, req.GetProjectId(), auditTemplateCreate, t.ID)
	return templateView(t, req.GetProjectId()), nil
}

// AddTemplateVersion adds an immutable version.
func (s *Server) AddTemplateVersion(ctx context.Context, req *manifestv1.AddTemplateVersionRequest) (*manifestv1.TemplateVersion, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTemplateCreate); err != nil {
		return nil, err
	}
	c, err := s.templateRequest(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	if err := validID("template_id", req.GetTemplateId()); err != nil {
		return nil, err
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	content, err := s.content(req.GetParameters(), req.GetManifest())
	if err != nil {
		return nil, err
	}
	v, err := s.templates.AddVersion(ctx, req.GetProjectId(), req.GetTemplateId(), c.Principal.ID, content, s.limits.MaxTemplateVersions)
	if err != nil {
		return nil, s.storeError(ctx, err)
	}
	s.record(ctx, c, req.GetProjectId(), auditVersionAdd, req.GetTemplateId())
	return s.versionProto(ctx, v)
}

// ListTemplates lists the Project's templates.
func (s *Server) ListTemplates(ctx context.Context, req *manifestv1.ListTemplatesRequest) (*manifestv1.ListTemplatesResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTemplateRead); err != nil {
		return nil, err
	}
	if _, err := s.templateRequest(ctx, req.GetProjectId()); err != nil {
		return nil, err
	}
	size, err := pageOf(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	organizationID, err := s.organizationOf(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	items, err := s.templates.ListVisible(ctx, req.GetProjectId(), organizationID, req.GetPageToken(), size+1)
	if err != nil {
		return nil, s.storeError(ctx, err)
	}
	resp := &manifestv1.ListTemplatesResponse{}
	if len(items) > size {
		items = items[:size]
		resp.NextPageToken = items[size-1].ID
	}
	for _, t := range items {
		resp.Templates = append(resp.Templates, templateView(t, req.GetProjectId()))
	}
	return resp, nil
}

// GetTemplate returns a template with one of its versions.
func (s *Server) GetTemplate(ctx context.Context, req *manifestv1.GetTemplateRequest) (*manifestv1.GetTemplateResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTemplateRead); err != nil {
		return nil, err
	}
	if _, err := s.templateRequest(ctx, req.GetProjectId()); err != nil {
		return nil, err
	}
	if err := validID("template_id", req.GetTemplateId()); err != nil {
		return nil, err
	}
	t, organizationID, err := s.findTemplate(ctx, req.GetProjectId(), req.GetTemplateId())
	if err != nil {
		return nil, err
	}
	v, err := s.templates.GetVisibleVersion(ctx, req.GetProjectId(), organizationID, req.GetTemplateId(), req.GetVersion())
	if err != nil {
		return nil, s.storeError(ctx, err)
	}
	version, err := s.versionProto(ctx, v)
	if err != nil {
		return nil, err
	}
	view := templateView(t, req.GetProjectId())
	if view.GetScope() != manifestv1.TemplateScope_TEMPLATE_SCOPE_PROJECT {
		version.CreatedBy = ""
	}
	return &manifestv1.GetTemplateResponse{Template: view, Version: version}, nil
}

// DeleteTemplate removes a template. What was made from it stays.
func (s *Server) DeleteTemplate(ctx context.Context, req *manifestv1.DeleteTemplateRequest) (*manifestv1.DeleteTemplateResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTemplateDelete); err != nil {
		return nil, err
	}
	c, err := s.templateRequest(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	if err := validID("template_id", req.GetTemplateId()); err != nil {
		return nil, err
	}
	if err := s.templates.Delete(ctx, req.GetProjectId(), req.GetTemplateId()); err != nil {
		return nil, s.storeError(ctx, err)
	}
	s.record(ctx, c, req.GetProjectId(), auditTemplateDelete, req.GetTemplateId())
	return &manifestv1.DeleteTemplateResponse{}, nil
}

func templateProto(t manifestrepo.Template) *manifestv1.Template {
	return &manifestv1.Template{
		TemplateId: t.ID, ProjectId: t.ProjectID, Name: t.Name, Description: t.Description,
		LatestVersion: t.LatestVersion, PublishedVersion: t.PublishedVersion, CreatedBy: t.CreatedBy,
		CreateTime: timestamppb.New(t.CreateTime), UpdateTime: timestamppb.New(t.UpdateTime),
	}
}

func (s *Server) versionProto(ctx context.Context, v manifestrepo.Version) (*manifestv1.TemplateVersion, error) {
	var params []template.Parameter
	if err := json.Unmarshal(v.Parameters, &params); err != nil {
		return nil, s.storeError(ctx, err)
	}
	out := &manifestv1.TemplateVersion{
		TemplateId: v.TemplateID, Version: v.Number, Manifest: v.Manifest, CreatedBy: v.CreatedBy,
		CreateTime: timestamppb.New(v.CreateTime),
	}
	for _, p := range params {
		var kind manifestv1.ParameterType
		for k, t := range parameterTypes {
			if t == p.Type {
				kind = k
			}
		}
		out.Parameters = append(out.Parameters, &manifestv1.TemplateParameter{Name: p.Name, Type: kind, Description: p.Description, DefaultValue: p.Default})
	}
	return out, nil
}
