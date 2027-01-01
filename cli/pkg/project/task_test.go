package project_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const taskID = "7c1d9e44-0b3a-4a55-9a0e-2f6b8c4d1e33"

type fakeTaskServer struct {
	projectv1.UnimplementedProjectServiceServer

	created     *projectv1.CreateTaskRequest
	extended    *projectv1.ExtendTaskRequest
	closedID    string
	environment *projectv1.CreateEnvironmentRequest
}

func (f *fakeTaskServer) CreateTask(_ context.Context, req *projectv1.CreateTaskRequest) (*projectv1.Task, error) {
	f.created = req
	return &projectv1.Task{TaskId: taskID, ProjectId: req.ProjectId, Description: req.Description}, nil
}

func (f *fakeTaskServer) ListTasks(context.Context, *projectv1.ListTasksRequest) (*projectv1.ListTasksResponse, error) {
	return &projectv1.ListTasksResponse{Tasks: []*projectv1.Task{{
		TaskId: taskID, Description: "try a sample",
		Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, Reason: "DeletionBlocked", Message: "database db1 has deletion protection"},
	}}}, nil
}

func (f *fakeTaskServer) ExtendTask(_ context.Context, req *projectv1.ExtendTaskRequest) (*projectv1.Task, error) {
	f.extended = req
	return &projectv1.Task{TaskId: req.TaskId}, nil
}

func (f *fakeTaskServer) CloseTask(_ context.Context, req *projectv1.CloseTaskRequest) (*projectv1.Task, error) {
	f.closedID = req.TaskId
	return &projectv1.Task{TaskId: req.TaskId}, nil
}

func (f *fakeTaskServer) CreateEnvironment(_ context.Context, req *projectv1.CreateEnvironmentRequest) (*projectv1.Environment, error) {
	f.environment = req
	return &projectv1.Environment{EnvironmentId: "env-1", Name: req.Name}, nil
}

func TestTasksCreate_SendsTheDescriptionAndExpiry(t *testing.T) {
	// Arrange
	fake := &fakeTaskServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "tasks", "create", "--project", testProjectID, "--description", "try a sample", "--ttl", "2h")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v\n%s", err, stdout.String())
	}
	if got := fake.created; got.GetProjectId() != testProjectID || got.GetDescription() != "try a sample" || got.GetTtlSeconds() != 7200 {
		t.Errorf("CreateTask got %v", got)
	}
	if !strings.Contains(stdout.String(), taskID) {
		t.Errorf("output = %q, want the task id", stdout.String())
	}
}

func TestTasksList_ShowsWhyACleanupIsBlocked(t *testing.T) {
	f, stdout := newTestFactory(t, &fakeTaskServer{})

	err := execProjectCommand(t, f, stdout, "project", "tasks", "list", "--project", testProjectID)

	if err != nil || !strings.Contains(stdout.String(), "DeletionBlocked") {
		t.Fatalf("err = %v, output = %q", err, stdout.String())
	}
}

func TestTasksExtend_SendsTheNewExpiry(t *testing.T) {
	fake := &fakeTaskServer{}
	f, stdout := newTestFactory(t, fake)

	err := execProjectCommand(t, f, stdout, "project", "tasks", "extend", taskID, "--project", testProjectID, "--ttl", "90m")

	if err != nil || fake.extended.GetTtlSeconds() != 5400 || fake.extended.GetTaskId() != taskID {
		t.Fatalf("err = %v, ExtendTask got %v", err, fake.extended)
	}
}

func TestTasksClose_NeedsConfirmation(t *testing.T) {
	fake := &fakeTaskServer{}
	f, stdout := newTestFactory(t, fake)

	// Without a terminal and without --yes nothing is closed.
	err := execProjectCommand(t, f, stdout, "project", "tasks", "close", taskID)
	if !errors.Is(err, cmdutil.ErrConfirmationRequired) || fake.closedID != "" {
		t.Fatalf("err = %v, closed %q", err, fake.closedID)
	}

	if err := execProjectCommand(t, f, stdout, "project", "tasks", "close", taskID, "--yes"); err != nil || fake.closedID != taskID {
		t.Fatalf("err = %v, closed %q", err, fake.closedID)
	}
}

func TestEnvironmentsCreate_InATask(t *testing.T) {
	fake := &fakeTaskServer{}
	f, stdout := newTestFactory(t, fake)

	err := execProjectCommand(t, f, stdout, "project", "environments", "create", "--project", testProjectID, "--name", "scratch", "--task", taskID)

	if err != nil || fake.environment.GetTaskId() != taskID {
		t.Fatalf("err = %v, CreateEnvironment got %v", err, fake.environment)
	}
}
