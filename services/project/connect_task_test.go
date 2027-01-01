package project_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

func newTaskServer(repo *fakeTaskRepo, envs *fakeEnvironmentService, authz *fakePermissionChecker, rec *fakeAuditRecorder) *project.Server {
	return project.NewServer(&fakeProjectService{}, envs, &fakeServiceEnablementService{}, authz,
		project.WithTasks(newTaskService(repo)), project.WithAuditRecorder(rec))
}

func testTask(state projectrepo.TaskLifecycle) projectrepo.Task {
	return projectrepo.Task{ID: "t1", ProjectID: testProjectUUID, State: state, CreatedAt: taskNow, ExpireTime: taskNow.Add(time.Hour), CreatedBy: "user-1"}
}

func TestServer_CreateTask_RecordsTheCallerAndDefaultsTheExpiry(t *testing.T) {
	// Arrange
	repo, rec := newFakeTaskRepo(), &fakeAuditRecorder{}
	s := newTaskServer(repo, &fakeEnvironmentService{}, newAllowAllPermissionChecker(), rec)

	// Act
	resp, err := s.CreateTask(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateTaskRequest{ProjectId: testProjectUUID, Description: "try a sample"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if got := repo.created[0]; got.CreatedBy != "user-1" || !got.ExpireTime.Equal(taskNow.Add(24*time.Hour)) {
		t.Fatalf("stored %+v", got)
	}
	if resp.GetStatus().GetPhase() != commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE {
		t.Fatalf("status = %v", resp.GetStatus())
	}
	if e := requireOneAuditEvent(t, rec); e.Action != "project.tasks.create" || e.ResourceID != "new" {
		t.Fatalf("audit = %+v", e)
	}
}

func TestServer_GetTask_ReportsAnotherProjectsTaskAsNotFound(t *testing.T) {
	other := testTask(projectrepo.TaskActive)
	other.ProjectID = "99999999-9999-9999-9999-999999999999"
	s := newTaskServer(newFakeTaskRepo(other), &fakeEnvironmentService{}, newAllowAllPermissionChecker(), &fakeAuditRecorder{})

	_, err := s.GetTask(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetTaskRequest{ProjectId: testProjectUUID, TaskId: "t1"})))

	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("err = %v, want NotFound", err)
	}
}

func TestServer_GetTask_StatusFollowsTheLifecycle(t *testing.T) {
	blocked := testTask(projectrepo.TaskClosing)
	blocked.CleanupBlocked, blocked.CleanupMessage = true, "database db1 has deletion protection"
	tests := []struct {
		task          projectrepo.Task
		phase         commonv1.ResourcePhase
		reason, shown string
	}{
		{testTask(projectrepo.TaskActive), commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Active", ""},
		{testTask(projectrepo.TaskClosing), commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "Closing", ""},
		{blocked, commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "DeletionBlocked", "database db1 has deletion protection"},
		{testTask(projectrepo.TaskClosed), commonv1.ResourcePhase_RESOURCE_PHASE_DELETED, "Closed", ""},
	}
	for _, tc := range tests {
		s := newTaskServer(newFakeTaskRepo(tc.task), &fakeEnvironmentService{}, newAllowAllPermissionChecker(), &fakeAuditRecorder{})

		resp, err := s.GetTask(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetTaskRequest{ProjectId: testProjectUUID, TaskId: "t1"})))

		if err != nil {
			t.Fatalf("GetTask: %v", err)
		}
		got := resp.GetStatus()
		if got.GetPhase() != tc.phase || got.GetReason() != tc.reason || got.GetMessage() != tc.shown {
			t.Errorf("status = %v, want %v/%s/%q", got, tc.phase, tc.reason, tc.shown)
		}
	}
}

func TestServer_CloseTask_NeedsBothTaskAndEnvironmentDeletePermissions(t *testing.T) {
	for _, held := range []string{project.PermissionTaskDelete, project.PermissionEnvironmentDelete} {
		repo := newFakeTaskRepo(testTask(projectrepo.TaskActive))
		s := newTaskServer(repo, &fakeEnvironmentService{}, newAllowOnly(held), &fakeAuditRecorder{})

		_, err := s.CloseTask(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CloseTaskRequest{TaskId: "t1"})))

		if connect.CodeOf(err) != connect.CodePermissionDenied || len(repo.closed) != 0 {
			t.Errorf("holding only %s: err = %v, closed = %v", held, err, repo.closed)
		}
	}
}

func TestServer_CloseTask_StartsClosing(t *testing.T) {
	repo, rec := newFakeTaskRepo(testTask(projectrepo.TaskActive)), &fakeAuditRecorder{}
	s := newTaskServer(repo, &fakeEnvironmentService{}, newAllowAllPermissionChecker(), rec)

	resp, err := s.CloseTask(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CloseTaskRequest{TaskId: "t1"})))

	if err != nil || resp.GetStatus().GetReason() != "Closing" {
		t.Fatalf("CloseTask = %v, %v", resp, err)
	}
	if e := requireOneAuditEvent(t, rec); e.Action != "project.tasks.close" || e.ProjectID != testProjectUUID {
		t.Fatalf("audit = %+v", e)
	}
}

func TestServer_CreateEnvironment_InATaskNeedsTheDeletePermissionToo(t *testing.T) {
	tests := map[string]struct {
		keys     []string
		wantCode connect.Code
	}{
		"create only":       {[]string{project.PermissionEnvironmentCreate}, connect.CodePermissionDenied},
		"create and delete": {[]string{project.PermissionEnvironmentCreate, project.PermissionEnvironmentDelete}, 0},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			envs := &fakeEnvironmentService{createResult: projectrepo.Environment{ID: "env-1", ProjectID: testProjectUUID, Name: "scratch", TaskID: "t1"}}
			s := newTaskServer(newFakeTaskRepo(), envs, newAllowOnly(tc.keys...), &fakeAuditRecorder{})

			resp, err := s.CreateEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: testProjectUUID, Name: "scratch", TaskId: "t1"})))

			assertRPCResult(t, err, tc.wantCode)
			if tc.wantCode != 0 {
				if envs.gotCreateProjectID != "" {
					t.Fatal("created despite the refusal")
				}
				return
			}
			if envs.gotCreateTaskID != "t1" || resp.GetTaskId() != "t1" {
				t.Fatalf("task = %q / %q", envs.gotCreateTaskID, resp.GetTaskId())
			}
		})
	}
}
