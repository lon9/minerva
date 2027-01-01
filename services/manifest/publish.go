package manifest

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/manifestrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/rbac"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
)

// organizationOf returns the Organization of a Project, "" when none is
// configured or the Project has none. A lookup that fails refuses the request:
// answering without it would be guessing what the caller may see.
func (s *Server) organizationOf(ctx context.Context, projectID string) (string, error) {
	if s.organizations == nil {
		return "", nil
	}
	id, err := s.organizations.OrganizationOf(ctx, projectID)
	if err != nil {
		s.logger.ErrorContext(ctx, "manifest: organization of a project", "project_id", projectID, "error", err)
		return "", connect.NewError(connect.CodeUnavailable, "manifest: the Organization of the Project could not be checked; try again")
	}
	return id, nil
}

// findTemplate returns a template the Project reads, with the Organization it
// was read through ("" for its own and common ones, which need none).
func (s *Server) findTemplate(ctx context.Context, projectID, templateID string) (manifestrepo.Template, string, error) {
	t, err := s.templates.GetVisible(ctx, projectID, "", templateID)
	if err == nil {
		return t, "", nil
	}
	if !errors.Is(err, manifestrepo.ErrNotFound) {
		return t, "", s.storeError(ctx, err)
	}
	organizationID, lookupErr := s.organizationOf(ctx, projectID)
	if lookupErr != nil {
		return t, "", lookupErr
	}
	if organizationID != "" {
		t, err = s.templates.GetVisible(ctx, projectID, organizationID, templateID)
	}
	if err != nil {
		return t, "", s.storeError(ctx, err)
	}
	return t, organizationID, nil
}

// templateView is a template as the Project projectID sees it: of another
// Project, only what was published.
func templateView(t manifestrepo.Template, projectID string) *manifestv1.Template {
	out := templateProto(t)
	switch {
	case t.ProjectID == "":
		out.Scope = manifestv1.TemplateScope_TEMPLATE_SCOPE_COMMON
		out.CreatedBy = ""
	case strings.EqualFold(t.ProjectID, projectID):
		out.Scope = manifestv1.TemplateScope_TEMPLATE_SCOPE_PROJECT
	default:
		out.Scope = manifestv1.TemplateScope_TEMPLATE_SCOPE_ORGANIZATION
		out.LatestVersion = t.PublishedVersion
		// The update time would tell when an unpublished version was added.
		out.UpdateTime = out.CreateTime
		out.CreatedBy = ""
	}
	return out
}

// ownerOf reports whether the principal owns the Organization.
func (s *Server) ownerOf(ctx context.Context, organizationID string, principal rbac.Principal) (bool, error) {
	// Only a User acts as an owner: a ServiceAccount can be stored as one, and
	// whoever manages that account would then act for the Organization.
	if principal.Type != rbac.PrincipalUser {
		return false, nil
	}
	role, err := s.organizations.Role(ctx, organizationID, principal.ID)
	if err != nil {
		s.logger.ErrorContext(ctx, "manifest: organization role", "organization_id", organizationID, "error", err)
		return false, connect.NewError(connect.CodeUnavailable, "manifest: your role in the Organization could not be checked; try again")
	}
	return role == organizationOwner, nil
}

func (s *Server) recordPublication(ctx context.Context, c caller.Caller, projectID, action, templateID, metadata string, outcome auditlog.Outcome) {
	s.audit.Record(ctx, auditlog.Event{
		ProjectID: projectID, ActorType: auditcaller.ActorType(c), ActorID: c.Principal.ID, Action: action,
		ResourceType: auditTemplate, ResourceID: templateID, Outcome: outcome,
		Metadata: auditlog.MetadataWithClientID(metadata, c.ClientID),
	})
}

// requireNotClosing refuses a Project whose deletion was requested or has
// begun: what it published then could outlive it. Permissions alone do not say
// so, since reading templates stays allowed (ADR-0090).
func (s *Server) requireNotClosing(ctx context.Context, projectID string) error {
	closing, err := s.organizations.Closing(ctx, projectID)
	if err != nil {
		s.logger.ErrorContext(ctx, "manifest: state of a project", "project_id", projectID, "error", err)
		return connect.NewError(connect.CodeUnavailable, "manifest: the state of the Project could not be checked; try again")
	}
	if closing {
		return connect.NewError(connect.CodeFailedPrecondition, "manifest: the Project is being deleted; it cannot publish templates")
	}
	return nil
}

// PublishTemplate makes one version of the Project's template readable by the
// Projects of its Organization. Members of an Organization create their own
// Projects, so a Project permission alone would let anyone put a template in
// front of everyone: it takes an owner of the Organization too.
func (s *Server) PublishTemplate(ctx context.Context, req *manifestv1.PublishTemplateRequest) (*manifestv1.Template, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTemplateRead); err != nil {
		return nil, err
	}
	c, err := s.templateRequest(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	if err := validID("template_id", req.GetTemplateId()); err != nil {
		return nil, err
	}
	if req.GetVersion() < 1 {
		return nil, invalid("name the version to publish")
	}
	if s.organizations == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "manifest: publishing to an Organization is not configured")
	}
	organizationID, err := s.organizationOf(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	if organizationID == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "manifest: the Project has no Organization to publish to")
	}
	owner, err := s.ownerOf(ctx, organizationID, c.Principal)
	if err != nil {
		return nil, err
	}
	metadata := auditlog.MetadataJSON(64, "organization_id", organizationID, "version", strconv.Itoa(int(req.GetVersion())))
	if !owner {
		s.recordPublication(ctx, c, req.GetProjectId(), auditTemplatePublish, req.GetTemplateId(), metadata, auditlog.OutcomeDenied)
		return nil, connect.NewError(connect.CodePermissionDenied, "manifest: only an owner of the Organization can publish a template")
	}
	if err := s.requireNotClosing(ctx, req.GetProjectId()); err != nil {
		return nil, err
	}
	err = s.templates.Publish(ctx, manifestrepo.Publication{
		ProjectID: req.GetProjectId(), TemplateID: req.GetTemplateId(), OrganizationID: organizationID,
		Version: req.GetVersion(), PublishedBy: c.Principal.ID,
	})
	if err != nil {
		return nil, s.storeError(ctx, err)
	}
	s.recordPublication(ctx, c, req.GetProjectId(), auditTemplatePublish, req.GetTemplateId(), metadata, auditlog.OutcomeSuccess)
	t, err := s.templates.GetVisible(ctx, req.GetProjectId(), "", req.GetTemplateId())
	if err != nil {
		return nil, s.storeError(ctx, err)
	}
	return templateView(t, req.GetProjectId()), nil
}

// ownsPublication reports whether the caller owns the Organization the
// template is published to. A failure to check counts as not: the caller may
// still hold the permission.
func (s *Server) ownsPublication(ctx context.Context, projectID, templateID string) bool {
	c, err := caller.FromContext(ctx)
	if err != nil || s.organizations == nil || s.templates == nil || validID("project_id", projectID) != nil || validID("template_id", templateID) != nil {
		return false
	}
	t, err := s.templates.GetVisible(ctx, projectID, "", templateID)
	if err != nil || t.PublishedOrganizationID == "" || !strings.EqualFold(t.ProjectID, projectID) {
		return false
	}
	owner, err := s.ownerOf(ctx, t.PublishedOrganizationID, c.Principal)
	return err == nil && owner
}

// UnpublishTemplate withdraws a publication. An owner of the Organization may,
// without any right in the Project, and so may who can delete its templates.
func (s *Server) UnpublishTemplate(ctx context.Context, req *manifestv1.UnpublishTemplateRequest) (*manifestv1.UnpublishTemplateResponse, error) {
	if !s.ownsPublication(ctx, req.GetProjectId(), req.GetTemplateId()) {
		if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTemplateDelete); err != nil {
			return nil, err
		}
	}
	c, err := s.templateRequest(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	if err := validID("template_id", req.GetTemplateId()); err != nil {
		return nil, err
	}
	if err := s.templates.Unpublish(ctx, req.GetProjectId(), req.GetTemplateId()); err != nil {
		return nil, s.storeError(ctx, err)
	}
	s.recordPublication(ctx, c, req.GetProjectId(), auditTemplateUnpublish, req.GetTemplateId(), "", auditlog.OutcomeSuccess)
	return &manifestv1.UnpublishTemplateResponse{}, nil
}
