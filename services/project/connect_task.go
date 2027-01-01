package project

import (
	"context"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/resourcestatus"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// taskService is the subset of *TaskService the Connect handler needs.
type taskService interface {
	CreateTask(ctx context.Context, spec TaskSpec) (projectrepo.Task, error)
	GetTask(ctx context.Context, id string) (projectrepo.Task, error)
	ListTasks(ctx context.Context, projectID string, pageSize int, pageToken string) ([]projectrepo.Task, string, error)
	ExtendTask(ctx context.Context, id string, ttl time.Duration) (projectrepo.Task, error)
	CloseTask(ctx context.Context, id string) (projectrepo.Task, error)
}

// WithTasks serves the Task RPCs (ADR-0157). Without it they are unimplemented.
func WithTasks(tasks taskService) ServerOption {
	return func(s *Server) { s.tasks = tasks }
}

var errTasksNotServed = connect.NewError(connect.CodeUnimplemented, "tasks are not served here")

func taskToProto(t projectrepo.Task) *projectv1.Task {
	out := &projectv1.Task{
		TaskId:       t.ID,
		ProjectId:    t.ProjectID,
		ParentTaskId: t.ParentTaskID,
		Description:  t.Description,
		CreatedBy:    t.CreatedBy,
		ClientId:     t.ClientID,
		CreateTime:   timestamppb.New(t.CreatedAt),
		ExpireTime:   timestamppb.New(t.ExpireTime),
		Status:       taskStatus(t),
	}
	if t.CloseTime != nil {
		out.CloseTime = timestamppb.New(*t.CloseTime)
	}
	return out
}

// taskStatus is the common view of a Task's lifecycle (ADR-0136).
func taskStatus(t projectrepo.Task) *commonv1.ResourceStatus {
	switch t.State {
	case projectrepo.TaskActive:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Active", "")
	case projectrepo.TaskClosing:
		if t.CleanupBlocked {
			return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "DeletionBlocked", t.CleanupMessage)
		}
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "Closing", t.CleanupMessage)
	case projectrepo.TaskClosed:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETED, "Closed", "")
	}
	return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_UNSPECIFIED, "Unknown", "")
}

func (s *Server) CreateTask(ctx context.Context, req *projectv1.CreateTaskRequest) (*projectv1.Task, error) {
	target := auditTarget{action: auditActionTaskCreate, resourceType: auditResourceTask, projectID: req.GetProjectId()}
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTaskCreate); err != nil {
		s.recordRefusal(ctx, target, err)
		return nil, err
	}
	if s.tasks == nil {
		return nil, errTasksNotServed
	}
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, err.Error()).WithCause(err)
	}
	t, err := s.tasks.CreateTask(ctx, TaskSpec{
		RequestID:    req.GetRequestId(),
		ProjectID:    req.GetProjectId(),
		ParentTaskID: req.GetParentTaskId(),
		Description:  req.GetDescription(),
		CreatedBy:    c.Principal.ID,
		ClientID:     c.ClientID,
		TTL:          time.Duration(req.GetTtlSeconds()) * time.Second,
	})
	target.resourceID = t.ID
	s.recordResult(ctx, target, err)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return taskToProto(t), nil
}

// taskOfProject returns the Task id if it belongs to projectID; another
// Project's Task is NOT_FOUND, so it cannot be read or changed by naming a
// Project the caller does have permission on.
func (s *Server) taskOfProject(ctx context.Context, projectID, id string) (projectrepo.Task, error) {
	if s.tasks == nil {
		return projectrepo.Task{}, errTasksNotServed
	}
	t, err := s.tasks.GetTask(ctx, id)
	if err != nil {
		return projectrepo.Task{}, s.connectError(ctx, err)
	}
	if t.ProjectID != projectID {
		return projectrepo.Task{}, s.connectError(ctx, projectrepo.ErrNotFound)
	}
	return t, nil
}

func (s *Server) GetTask(ctx context.Context, req *projectv1.GetTaskRequest) (*projectv1.Task, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTaskRead); err != nil {
		return nil, err
	}
	t, err := s.taskOfProject(ctx, req.GetProjectId(), req.GetTaskId())
	if err != nil {
		return nil, err
	}
	return taskToProto(t), nil
}

func (s *Server) ListTasks(ctx context.Context, req *projectv1.ListTasksRequest) (*projectv1.ListTasksResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTaskRead); err != nil {
		return nil, err
	}
	if s.tasks == nil {
		return nil, errTasksNotServed
	}
	tasks, next, err := s.tasks.ListTasks(ctx, req.GetProjectId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*projectv1.Task, len(tasks))
	for i, t := range tasks {
		out[i] = taskToProto(t)
	}
	return &projectv1.ListTasksResponse{Tasks: out, NextPageToken: next}, nil
}

func (s *Server) ExtendTask(ctx context.Context, req *projectv1.ExtendTaskRequest) (*projectv1.Task, error) {
	target := auditTarget{action: auditActionTaskExtend, resourceType: auditResourceTask, projectID: req.GetProjectId(), resourceID: req.GetTaskId()}
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTaskUpdate); err != nil {
		s.recordRefusal(ctx, target, err)
		return nil, err
	}
	if _, err := s.taskOfProject(ctx, req.GetProjectId(), req.GetTaskId()); err != nil {
		return nil, err
	}
	t, err := s.tasks.ExtendTask(ctx, req.GetTaskId(), time.Duration(req.GetTtlSeconds())*time.Second)
	s.recordResult(ctx, target, err)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return taskToProto(t), nil
}

// CloseTask needs the permission to delete Environments as well as to delete
// Tasks, because that is what closing does. It takes the Project from the
// stored Task, never from the request.
func (s *Server) CloseTask(ctx context.Context, req *projectv1.CloseTaskRequest) (*projectv1.Task, error) {
	if s.tasks == nil {
		return nil, errTasksNotServed
	}
	current, err := s.tasks.GetTask(ctx, req.GetTaskId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	target := auditTarget{action: auditActionTaskClose, resourceType: auditResourceTask, projectID: current.ProjectID, resourceID: current.ID}
	for _, permission := range []string{PermissionTaskDelete, PermissionEnvironmentDelete} {
		if err := s.requirePermission(ctx, current.ProjectID, permission); err != nil {
			s.recordRefusal(ctx, target, err)
			return nil, err
		}
	}
	t, err := s.tasks.CloseTask(ctx, current.ID)
	s.recordResult(ctx, target, err)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return taskToProto(t), nil
}
