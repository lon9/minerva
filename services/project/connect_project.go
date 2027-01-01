package project

import (
	"context"
	"uuid"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

func projectToProto(p projectrepo.Project) *projectv1.Project {
	out := &projectv1.Project{
		ProjectId:      p.ID,
		Name:           p.Name,
		CreatedBy:      p.CreatedBy,
		OrganizationId: p.OrganizationID,
		CreateTime:     timestamppb.New(p.CreatedAt),
		UpdateTime:     timestamppb.New(p.UpdatedAt),
		State:          projectStateToProto(p.State),
		ClusterId:      p.ClusterID,
		ClusterArch:    p.ClusterArch,
		Status:         projectStatus(p, statusNow(), -1),
		Etag:           ProjectETag(p),
	}
	if p.DeleteRequestedAt != nil {
		out.DeleteRequestTime = timestamppb.New(*p.DeleteRequestedAt)
	}
	if p.State == projectrepo.StateDeleteRequested && p.DeleteRequestedAt != nil {
		out.GracePeriodExpireTime = timestamppb.New(p.DeleteRequestedAt.Add(DeletionGracePeriod))
	}
	return out
}

func projectStateToProto(state projectrepo.ProjectState) projectv1.ProjectState {
	switch state {
	case projectrepo.StateActive:
		return projectv1.ProjectState_PROJECT_STATE_ACTIVE
	case projectrepo.StateDeleteRequested:
		return projectv1.ProjectState_PROJECT_STATE_DELETE_REQUESTED
	case projectrepo.StateDeleting:
		return projectv1.ProjectState_PROJECT_STATE_DELETING
	case projectrepo.StateDeleted:
		return projectv1.ProjectState_PROJECT_STATE_DELETED
	default:
		return projectv1.ProjectState_PROJECT_STATE_UNSPECIFIED
	}
}

func (s *Server) CreateProject(ctx context.Context, req *projectv1.CreateProjectRequest) (*projectv1.Project, error) {
	createdBy, err := callerPrincipalID(ctx)
	if err != nil {
		return nil, err
	}
	// An id that is not a UUID would only fail in the Organization Service's query and come back as
	// an internal error; an empty one keeps the service's own refusal.
	if orgID := req.GetOrganizationId(); orgID != "" {
		if _, err := uuid.Parse(orgID); err != nil {
			return nil, connect.Errorf(connect.CodeInvalidArgument, "organization_id %q is not an Organization id; use the id shown by organizations list", orgID)
		}
	}
	p, err := s.projects.CreateProject(ctx, req.GetName(), createdBy, req.GetOrganizationId())
	if err != nil {
		// Not recorded: with no project created there is no project_id to
		// scope the event to.
		return nil, s.connectError(ctx, err)
	}
	s.recordProjectEvent(ctx, auditActionProjectCreate, p.ID, auditlog.OutcomeSuccess, projectNameMetadata(p.Name))
	s.recordProjectCreatedEvent(ctx, p.ID, p.Name)
	return projectToProto(p), nil
}

// UpdateProject renames a Project. A blank name is refused after the
// permission check (so an unauthorised caller learns nothing) and before
// anything is recorded, since it is not an attempt on the Project.
func (s *Server) UpdateProject(ctx context.Context, req *projectv1.UpdateProjectRequest) (*projectv1.Project, error) {
	projectID, name := req.GetProjectId(), req.GetResource().GetName()
	if err := s.requirePermission(ctx, projectID, PermissionProjectUpdate); err != nil {
		if outcome, ok := permissionRefusalOutcome(err); ok {
			s.recordUpdateAttempt(ctx, projectID, name, outcome)
		}
		return nil, err
	}
	resource := req.GetResource()
	if resource == nil {
		resource = &projectv1.Project{}
	}
	if err := requireNameOnlyMask(resource, req.GetUpdateMask()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	if err := requireName(name); err != nil {
		return nil, err
	}
	p, err := s.projects.UpdateProject(ctx, projectID, name, resource.GetEtag())
	if err != nil {
		s.recordUpdateAttempt(ctx, projectID, name, auditlog.OutcomeError)
		return nil, s.connectError(ctx, err)
	}
	s.recordUpdateAttempt(ctx, projectID, name, auditlog.OutcomeSuccess)
	return projectToProto(p), nil
}

func (s *Server) GetProject(ctx context.Context, req *projectv1.GetProjectRequest) (*projectv1.Project, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionProjectRead); err != nil {
		return nil, err
	}
	p, err := s.projects.GetProject(ctx, req.GetProjectId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return projectToProto(p), nil
}

func (s *Server) ListProjects(ctx context.Context, req *projectv1.ListProjectsRequest) (*projectv1.ListProjectsResponse, error) {
	callerID, err := callerPrincipalID(ctx)
	if err != nil {
		return nil, err
	}
	projects, nextPageToken, err := s.projects.ListProjects(ctx, callerID, req.GetOrganizationId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoProjects := make([]*projectv1.Project, len(projects))
	for i, p := range projects {
		protoProjects[i] = projectToProto(p)
	}
	return &projectv1.ListProjectsResponse{Projects: protoProjects, NextPageToken: nextPageToken}, nil
}

func (s *Server) DeleteProject(ctx context.Context, req *projectv1.DeleteProjectRequest) (*projectv1.DeleteProjectResponse, error) {
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionProjectDelete); err != nil {
		if outcome, ok := permissionRefusalOutcome(err); ok {
			s.recordDeleteAttempt(ctx, projectID, outcome)
		}
		return nil, err
	}
	if err := s.projects.DeleteProject(ctx, projectID); err != nil {
		s.recordDeleteAttempt(ctx, projectID, auditlog.OutcomeError)
		return nil, s.connectError(ctx, err)
	}
	s.recordDeleteAttempt(ctx, projectID, auditlog.OutcomeSuccess)
	s.recordProjectDeleteRequestedEvent(ctx, projectID)
	// The grace period keeps the data, not the running workloads (DES-20).
	if err := s.setProjectSuspended(ctx, projectID, true); err != nil {
		return nil, suspendFailure("the Project's deletion was requested")
	}
	return &projectv1.DeleteProjectResponse{}, nil
}

// UndeleteProject cancels a pending deletion. It is guarded by the same
// permission as DeleteProject: whoever may schedule a deletion may cancel it.
func (s *Server) UndeleteProject(ctx context.Context, req *projectv1.UndeleteProjectRequest) (*projectv1.Project, error) {
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionProjectDelete); err != nil {
		if outcome, ok := permissionRefusalOutcome(err); ok {
			s.recordUndeleteAttempt(ctx, projectID, outcome)
		}
		return nil, err
	}
	restored, err := s.projects.UndeleteProject(ctx, projectID)
	if err != nil {
		// A retry after a failed resume finds the Project ACTIVE; finish the resume only.
		p, retry := s.restoredAfterRetry(ctx, projectID, err)
		if !retry {
			s.recordUndeleteAttempt(ctx, projectID, auditlog.OutcomeError)
			return nil, s.connectError(ctx, err)
		}
		if err := s.setProjectSuspended(ctx, projectID, false); err != nil {
			return nil, suspendFailure("the Project was restored")
		}
		return projectToProto(p), nil
	}
	s.recordUndeleteAttempt(ctx, projectID, auditlog.OutcomeSuccess)
	s.recordProjectUndeletedEvent(ctx, projectID)
	if err := s.setProjectSuspended(ctx, projectID, false); err != nil {
		return nil, suspendFailure("the Project was restored")
	}
	return projectToProto(restored), nil
}
