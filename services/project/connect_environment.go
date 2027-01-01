package project

import (
	"context"
	"fmt"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/managedlabel"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

func environmentToProto(e projectrepo.Environment) *projectv1.Environment {
	return &projectv1.Environment{
		EnvironmentId: e.ID,
		ProjectId:     e.ProjectID,
		Name:          e.Name,
		ClusterId:     e.ClusterID,
		ClusterArch:   e.ClusterArch,
		Etag:          etag.FromTime(e.UpdatedAt),
		Labels:        e.Labels,
		CreateTime:    timestamppb.New(e.CreatedAt),
		TaskId:        e.TaskID,
	}
}

func (s *Server) CreateEnvironment(ctx context.Context, req *projectv1.CreateEnvironmentRequest) (*projectv1.Environment, error) {
	target := auditTarget{action: auditActionEnvironmentCreate, resourceType: auditResourceEnvironment, projectID: req.GetProjectId()}
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionEnvironmentCreate); err != nil {
		s.recordRefusal(ctx, target, err)
		return nil, err
	}
	// An Environment a Task owns is deleted without anyone asking again, so
	// creating one needs the permission to delete it (ADR-0157).
	taskID := req.GetTaskId()
	if taskID != "" {
		if err := s.requirePermission(ctx, req.GetProjectId(), PermissionEnvironmentDelete); err != nil {
			s.recordRefusal(ctx, target, err)
			return nil, err
		}
	}
	if err := requireName(req.GetName()); err != nil {
		return nil, err
	}
	if err := requireLabels(req.GetLabels()); err != nil {
		return nil, err
	}
	var e projectrepo.Environment
	var err error
	if taskID == "" {
		e, err = s.environments.CreateEnvironment(ctx, req.GetProjectId(), req.GetName(), req.GetLabels())
	} else {
		e, err = s.environments.CreateOwnedEnvironment(ctx, req.GetProjectId(), taskID, req.GetName(), req.GetLabels())
	}
	target.resourceID = e.ID
	s.recordResult(ctx, target, err)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	created := environmentToProto(e)
	s.fillEnvironmentStatuses(ctx, []*projectv1.Environment{created})
	return created, nil
}

// GetEnvironment authorises against the caller-supplied project_id first and
// only then resolves the environment, so an unauthorised caller learns nothing
// about which ids exist. An environment belonging to a different project is
// reported as NOT_FOUND rather than PERMISSION_DENIED for the same reason.
func (s *Server) GetEnvironment(ctx context.Context, req *projectv1.GetEnvironmentRequest) (*projectv1.Environment, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionEnvironmentRead); err != nil {
		return nil, err
	}
	e, err := s.environments.GetEnvironment(ctx, req.GetEnvironmentId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if e.ProjectID != req.GetProjectId() {
		return nil, s.connectError(ctx, projectrepo.ErrNotFound)
	}
	resp := environmentToProto(e)
	s.fillEnvironmentStatuses(ctx, []*projectv1.Environment{resp})
	return resp, nil
}

func (s *Server) ListEnvironments(ctx context.Context, req *projectv1.ListEnvironmentsRequest) (*projectv1.ListEnvironmentsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionEnvironmentRead); err != nil {
		return nil, err
	}
	environments, err := s.environments.ListEnvironments(ctx, req.GetProjectId(), req.GetName())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoEnvironments := make([]*projectv1.Environment, len(environments))
	for i, e := range environments {
		protoEnvironments[i] = environmentToProto(e)
	}
	s.fillEnvironmentStatuses(ctx, protoEnvironments)
	return &projectv1.ListEnvironmentsResponse{Environments: protoEnvironments}, nil
}

// UpdateEnvironment changes an Environment's name and/or labels. Like
// GetEnvironment it authorises against the caller-supplied project_id first, and
// reports an environment of another project as NOT_FOUND, so a caller cannot
// change an environment of a project it has no permission on by naming a
// project it does. Only "name" and "labels" can be named in update_mask; a field
// the mask leaves out keeps its current value. A resource.etag that is not the
// current one is refused with ABORTED.
func (s *Server) UpdateEnvironment(ctx context.Context, req *projectv1.UpdateEnvironmentRequest) (*projectv1.Environment, error) {
	projectID := req.GetProjectId()
	target := auditTarget{action: auditActionEnvironmentUpdate, resourceType: auditResourceEnvironment, projectID: projectID, resourceID: req.GetEnvironmentId()}
	if err := s.requirePermission(ctx, projectID, PermissionEnvironmentUpdate); err != nil {
		s.recordRefusal(ctx, target, err)
		return nil, err
	}
	resource := req.GetResource()
	if resource == nil {
		resource = &projectv1.Environment{}
	}
	mask, err := environmentUpdateMask(resource, req.GetUpdateMask())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if mask.name {
		if err := requireName(resource.GetName()); err != nil {
			return nil, err
		}
	}
	if mask.labels {
		if err := requireLabels(resource.GetLabels()); err != nil {
			return nil, err
		}
	}
	current, err := s.environments.GetEnvironment(ctx, req.GetEnvironmentId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if current.ProjectID != projectID {
		return nil, s.connectError(ctx, projectrepo.ErrNotFound)
	}
	if err := etag.Check(etag.FromTime(current.UpdatedAt), resource.GetEtag()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	name, labels := current.Name, current.Labels
	if mask.name {
		name = resource.GetName()
	}
	if mask.labels {
		labels = resource.GetLabels()
	}
	e, err := s.environments.UpdateEnvironment(ctx, current.ID, name, labels, current.UpdatedAt)
	s.recordResult(ctx, target, err)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return environmentToProto(e), nil
}

// environmentFields are the Environment fields an update_mask named.
type environmentFields struct{ name, labels bool }

// environmentUpdateMask accepts a mask that names "name" and/or "labels" and
// nothing else: they are the only fields of an Environment an update can change.
func environmentUpdateMask(resource proto.Message, mask *fieldmaskpb.FieldMask) (environmentFields, error) {
	paths, err := fieldmask.Resolve(resource, mask)
	if err != nil {
		return environmentFields{}, err
	}
	var f environmentFields
	for _, p := range paths {
		switch p {
		case "name":
			f.name = true
		case "labels":
			f.labels = true
		default:
			return environmentFields{}, fmt.Errorf("%w: only \"name\" and \"labels\" can be updated, got %v", fieldmask.ErrInvalidMask, paths)
		}
	}
	return f, nil
}

// requireLabels refuses labels other than the reserved managed-by label.
func requireLabels(labels map[string]string) error {
	if err := managedlabel.Validate(labels); err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	return nil
}

// DeleteEnvironment authorises and scopes like UpdateEnvironment: the permission
// is checked on the caller-supplied project_id, and an environment of another
// project is reported as NOT_FOUND.
func (s *Server) DeleteEnvironment(ctx context.Context, req *projectv1.DeleteEnvironmentRequest) (*projectv1.DeleteEnvironmentResponse, error) {
	projectID := req.GetProjectId()
	target := auditTarget{action: auditActionEnvironmentDelete, resourceType: auditResourceEnvironment, projectID: projectID, resourceID: req.GetEnvironmentId()}
	if err := s.requirePermission(ctx, projectID, PermissionEnvironmentDelete); err != nil {
		s.recordRefusal(ctx, target, err)
		return nil, err
	}
	env, err := s.environments.GetEnvironment(ctx, req.GetEnvironmentId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if env.ProjectID != projectID {
		return nil, s.connectError(ctx, projectrepo.ErrNotFound)
	}
	err = s.environments.DeleteEnvironment(ctx, req.GetEnvironmentId())
	s.recordResult(ctx, target, err)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &projectv1.DeleteEnvironmentResponse{}, nil
}

// requireNameOnlyMask accepts a mask that names "name" and nothing else: it is the
// only field of a Project an update can change.
func requireNameOnlyMask(resource proto.Message, mask *fieldmaskpb.FieldMask) error {
	paths, err := fieldmask.Resolve(resource, mask)
	if err != nil {
		return err
	}
	if len(paths) != 1 || paths[0] != "name" {
		return fmt.Errorf("%w: only \"name\" can be updated, got %v", fieldmask.ErrInvalidMask, paths)
	}
	return nil
}
