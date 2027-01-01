// Package taskowner lets a service create resources a Task owns (ADR-0157): it
// asks Project Service whether the Task is open, before and after creating.
package taskowner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

var (
	// ErrNotOpen refuses a task_id that does not name an open Task of the Project.
	ErrNotOpen = errors.New("task_id is not an open task of this project: create a new task, or omit task_id")
	// ErrUnavailable refuses a task_id on a service that cannot check it: the
	// resource must never be created without the ownership that was asked for.
	ErrUnavailable = errors.New("task_id is not supported by this installation")
)

// Checker reports whether taskID is an open Task of projectID.
type Checker interface {
	CheckOpen(ctx context.Context, projectID, taskID string) error
}

type platformClient interface {
	CheckTaskOpen(ctx context.Context, in *projectv1.CheckTaskOpenRequest, opts ...grpc.CallOption) (*projectv1.CheckTaskOpenResponse, error)
}

type projectChecker struct{ client platformClient }

// NewChecker asks Project Service's ProjectPlatformAdminService.
func NewChecker(client platformClient) Checker { return projectChecker{client} }

func (c projectChecker) CheckOpen(ctx context.Context, projectID, taskID string) error {
	_, err := c.client.CheckTaskOpen(ctx, &projectv1.CheckTaskOpenRequest{ProjectId: projectID, TaskId: taskID})
	switch {
	case status.Code(err) == codes.FailedPrecondition:
		return ErrNotOpen
	case err != nil:
		return fmt.Errorf("taskowner: check task %s: %w", taskID, err)
	}
	return nil
}

// Create runs create for a resource taskID is to own, or just create when
// taskID is empty. The Task is checked again afterwards: one that closed in
// between may already have been cleaned up, so the resource is undone. Once the
// second check passes, the resource exists while the Task is still open, and
// its cleanup will see it.
func Create[T any](ctx context.Context, checker Checker, projectID, taskID string, create func() (T, error), undo func(context.Context, T) error) (T, error) {
	var zero T
	if taskID == "" {
		return create()
	}
	if checker == nil {
		return zero, ErrUnavailable
	}
	if err := checker.CheckOpen(ctx, projectID, taskID); err != nil {
		return zero, err
	}
	created, err := create()
	if err != nil {
		return zero, err
	}
	if err := checker.CheckOpen(ctx, projectID, taskID); err != nil {
		if undoErr := undo(context.WithoutCancel(ctx), created); undoErr != nil {
			slog.ErrorContext(ctx, "taskowner: a resource of a closed task was not removed", "project_id", projectID, "task_id", taskID, "error", undoErr)
		}
		return zero, err
	}
	return created, nil
}

// ConnectError is the RPC error for this package's refusals, or nil for any
// other error.
func ConnectError(err error) error {
	if errors.Is(err, ErrNotOpen) || errors.Is(err, ErrUnavailable) {
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	}
	return nil
}
