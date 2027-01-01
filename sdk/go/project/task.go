package project

import (
	"context"
	"iter"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateTask creates a Task (ADR-0157): a unit of temporary work that deletes
// the Environments created with its task_id when it expires or is closed.
// TtlSeconds 0 means 24 hours.
func (c *Client) CreateTask(ctx context.Context, req *projectv1.CreateTaskRequest) (*projectv1.Task, error) {
	return c.svc.CreateTask(ctx, req)
}

// GetTask returns the Task identified by taskID under projectID.
func (c *Client) GetTask(ctx context.Context, projectID, taskID string) (*projectv1.Task, error) {
	return c.svc.GetTask(ctx, &projectv1.GetTaskRequest{ProjectId: projectID, TaskId: taskID})
}

// ListTasks lazily iterates the Tasks of projectID, newest first.
func (c *Client) ListTasks(ctx context.Context, projectID string) iter.Seq2[*projectv1.Task, error] {
	return paging.All(func(pageToken string) ([]*projectv1.Task, string, error) {
		resp, err := c.svc.ListTasks(ctx, &projectv1.ListTasksRequest{ProjectId: projectID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Tasks, resp.NextPageToken, nil
	})
}

// ExtendTask moves an open Task's expiry to req.TtlSeconds from now. It only
// moves it later.
func (c *Client) ExtendTask(ctx context.Context, req *projectv1.ExtendTaskRequest) (*projectv1.Task, error) {
	return c.svc.ExtendTask(ctx, req)
}

// CloseTask permanently deletes what the Task and its children own. It returns
// while the cleanup is still running; the returned status says so.
func (c *Client) CloseTask(ctx context.Context, taskID string) (*projectv1.Task, error) {
	return c.svc.CloseTask(ctx, &projectv1.CloseTaskRequest{TaskId: taskID})
}
