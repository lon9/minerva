package svcoperator

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// TaskPurger deletes what a closed Task owns in one service (ADR-0157). It is
// idempotent and returns how many resources are still being removed. A
// *TaskRefusal says what a user has to change first.
type TaskPurger interface {
	PurgeTask(ctx context.Context, projectID, taskID string) (remaining int, err error)
}

// TaskRefusal is a deletion a service refuses. Reason is shown to the Project's
// users.
type TaskRefusal struct{ Reason string }

func (r *TaskRefusal) Error() string { return r.Reason }

// OnTaskClosed is the body of a service's OnTaskClosed RPC. Only a trusted
// system service may call it.
func OnTaskClosed(ctx context.Context, header caller.Headers, req *serviceoperatorv1.OnTaskClosedRequest, purger TaskPurger) (*serviceoperatorv1.OnTaskClosedResponse, error) {
	c, err := caller.FromHeaders(header)
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	// Both are required: an empty task_id would mean "owned by no Task".
	if req.GetProjectId() == "" || req.GetTaskId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "svcoperator: project_id and task_id must not be empty")
	}
	resp := &serviceoperatorv1.OnTaskClosedResponse{Status: serviceoperatorv1.OnTaskClosedResponse_STATUS_DONE}
	remaining, err := purger.PurgeTask(ctx, req.GetProjectId(), req.GetTaskId())
	var refusal *TaskRefusal
	switch {
	case errors.As(err, &refusal):
		resp.Status, resp.Reason = serviceoperatorv1.OnTaskClosedResponse_STATUS_FAILED, refusal.Reason
	case err != nil:
		slog.ErrorContext(ctx, "svcoperator: delete a closed task's resources", "project_id", req.GetProjectId(), "task_id", req.GetTaskId(), "error", err)
		return nil, connect.NewError(connect.CodeInternal, "svcoperator: deleting the task's resources failed")
	case remaining > 0:
		resp.Status = serviceoperatorv1.OnTaskClosedResponse_STATUS_IN_PROGRESS
	}
	return resp, nil
}
