package project_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/svcgraph"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

type fakeDeletionTaskLister struct {
	tasks map[string][]projectrepo.DeletionTask
	err   error
}

func (f *fakeDeletionTaskLister) ListTasks(_ context.Context, projectID string) ([]projectrepo.DeletionTask, error) {
	return f.tasks[projectID], f.err
}

type fakeServiceRegistry struct {
	services []project.RegisteredService
	err      error
}

func (f *fakeServiceRegistry) ListRegisteredServices(context.Context) ([]project.RegisteredService, error) {
	return f.services, f.err
}

func newDeletionStatusServer(t *testing.T, states *fakeProjectStates, tasks *fakeDeletionTaskLister, reg *fakeServiceRegistry) *project.PlatformServer {
	t.Helper()
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, states,
		project.WithDeletionStatusReader(tasks, reg))
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	return srv
}

func TestPlatformServer_GetProjectDeletion_ReturnsStateTasksStagesAndEdges(t *testing.T) {
	// Arrange
	requestedAt := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	updatedAt := requestedAt.Add(time.Hour)
	states := &fakeProjectStates{projects: map[string]projectrepo.Project{testProjectUUID: {
		ID: testProjectUUID, State: projectrepo.StateDeleting, DeleteRequestedAt: &requestedAt,
	}}}
	tasks := &fakeDeletionTaskLister{tasks: map[string][]projectrepo.DeletionTask{testProjectUUID: {
		{ProjectID: testProjectUUID, ServiceName: "build", State: projectrepo.TaskFailed, Attempts: 5, LastError: "boom", UpdatedAt: updatedAt},
		{ProjectID: testProjectUUID, ServiceName: "iam", State: projectrepo.TaskPending},
		{ProjectID: testProjectUUID, ServiceName: "registry", State: projectrepo.TaskSkipped, SkippedBy: "operator-1", SkipReason: "purged by hand"},
	}}}
	reg := &fakeServiceRegistry{services: []project.RegisteredService{
		{Name: "build", DependsOn: []svcgraph.Edge{{To: "registry", Kind: svcgraph.Hard}, {To: "iam", Kind: svcgraph.Hard}}},
		{Name: "registry", DependsOn: []svcgraph.Edge{{To: "iam", Kind: svcgraph.Soft}}},
		{Name: "iam"},
		{Name: "notification"}, // not a destination of this Project
	}}
	srv := newDeletionStatusServer(t, states, tasks, reg)
	req := withHeaders(&projectv1.GetProjectDeletionRequest{ProjectId: testProjectUUID}, operatorHeaders())

	// Act
	resp, err := srv.GetProjectDeletion(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("GetProjectDeletion: %v", err)
	}
	m := resp
	if m.GetState() != projectv1.ProjectState_PROJECT_STATE_DELETING {
		t.Errorf("state = %v", m.GetState())
	}
	if !m.GetDeleteRequestTime().AsTime().Equal(requestedAt) {
		t.Errorf("delete_requested_at = %v", m.GetDeleteRequestTime().AsTime())
	}
	if want := requestedAt.Add(project.DeletionGracePeriod); !m.GetGracePeriodExpireTime().AsTime().Equal(want) {
		t.Errorf("grace_period_expires_at = %v, want %v", m.GetGracePeriodExpireTime().AsTime(), want)
	}
	if len(m.GetTasks()) != 3 {
		t.Fatalf("tasks = %v", m.GetTasks())
	}
	wantStage := map[string]int32{"build": 0, "registry": 1, "iam": 2}
	byName := map[string]*projectv1.ProjectDeletionTask{}
	for _, task := range m.GetTasks() {
		byName[task.GetServiceName()] = task
		if task.GetStage() != wantStage[task.GetServiceName()] {
			t.Errorf("%s stage = %d, want %d", task.GetServiceName(), task.GetStage(), wantStage[task.GetServiceName()])
		}
	}
	b := byName["build"]
	if b.GetState() != projectv1.ProjectDeletionTaskState_PROJECT_DELETION_TASK_STATE_FAILED || b.GetAttempts() != 5 ||
		b.GetLastError() != "boom" || !b.GetUpdateTime().AsTime().Equal(updatedAt) {
		t.Errorf("build task = %v", b)
	}
	if r := byName["registry"]; r.GetSkippedBy() != "operator-1" || r.GetSkipReason() != "purged by hand" {
		t.Errorf("registry skipped_by/skip_reason = %q/%q, want operator-1/purged by hand", r.GetSkippedBy(), r.GetSkipReason())
	}
	if len(m.GetEdges()) != 3 {
		t.Fatalf("edges = %v, want 3 (notification is not a destination)", m.GetEdges())
	}
	kinds := map[[2]string]projectv1.ProjectDeletionEdgeKind{}
	for _, e := range m.GetEdges() {
		kinds[[2]string{e.GetFromService(), e.GetToService()}] = e.GetKind()
	}
	if kinds[[2]string{"registry", "iam"}] != projectv1.ProjectDeletionEdgeKind_PROJECT_DELETION_EDGE_KIND_SOFT ||
		kinds[[2]string{"build", "iam"}] != projectv1.ProjectDeletionEdgeKind_PROJECT_DELETION_EDGE_KIND_HARD {
		t.Errorf("edge kinds = %v", kinds)
	}
}

func TestPlatformServer_GetProjectDeletion_Guards(t *testing.T) {
	deleting := projectrepo.Project{ID: testProjectUUID, State: projectrepo.StateDeleting}
	tests := []struct {
		name      string
		headers   map[string]string
		projectID string
		project   *projectrepo.Project
		want      connect.Code
	}{
		{"non-operator is denied", map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "u-1"}, testProjectUUID, &deleting, connect.CodePermissionDenied},
		{"empty project_id", operatorHeaders(), "", &deleting, connect.CodeInvalidArgument},
		{"malformed project_id", operatorHeaders(), "not-a-uuid", &deleting, connect.CodeInvalidArgument},
		{"unknown project", operatorHeaders(), testProjectUUID, nil, connect.CodeNotFound},
		{"ACTIVE project is not being deleted", operatorHeaders(), testProjectUUID,
			&projectrepo.Project{ID: testProjectUUID, State: projectrepo.StateActive}, connect.CodeNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			states := &fakeProjectStates{projects: map[string]projectrepo.Project{}}
			if tc.project != nil {
				states.projects[tc.project.ID] = *tc.project
			}
			srv := newDeletionStatusServer(t, states, &fakeDeletionTaskLister{}, &fakeServiceRegistry{})
			req := withHeaders(&projectv1.GetProjectDeletionRequest{ProjectId: tc.projectID}, tc.headers)

			// Act
			_, err := srv.GetProjectDeletion(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v (err %v), want %v", connect.CodeOf(err), err, tc.want)
			}
		})
	}
}

func TestPlatformServer_GetProjectDeletion_UnimplementedWithoutStatusReader(t *testing.T) {
	// Arrange
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	req := withHeaders(&projectv1.GetProjectDeletionRequest{ProjectId: testProjectUUID}, operatorHeaders())

	// Act
	_, err = srv.GetProjectDeletion(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want Unimplemented", connect.CodeOf(err))
	}
}

func TestPlatformServer_GetProjectDeletion_HidesInternalErrors(t *testing.T) {
	deleting := map[string]projectrepo.Project{testProjectUUID: {ID: testProjectUUID, State: projectrepo.StateDeleting}}
	tests := []struct {
		name   string
		states *fakeProjectStates
		tasks  *fakeDeletionTaskLister
		reg    *fakeServiceRegistry
	}{
		{"project lookup", &fakeProjectStates{err: errors.New("secret-db-detail")}, &fakeDeletionTaskLister{}, &fakeServiceRegistry{}},
		{"task listing", &fakeProjectStates{projects: deleting}, &fakeDeletionTaskLister{err: errors.New("secret-db-detail")}, &fakeServiceRegistry{}},
		{"registry", &fakeProjectStates{projects: deleting}, &fakeDeletionTaskLister{}, &fakeServiceRegistry{err: errors.New("secret-db-detail")}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			srv := newDeletionStatusServer(t, tc.states, tc.tasks, tc.reg)
			req := withHeaders(&projectv1.GetProjectDeletionRequest{ProjectId: testProjectUUID}, operatorHeaders())

			// Act
			_, err := srv.GetProjectDeletion(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			if connect.CodeOf(err) != connect.CodeInternal {
				t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
			}
			if err != nil && strings.Contains(err.Error(), "secret-db-detail") {
				t.Errorf("error leaks internals: %v", err)
			}
		})
	}
}

func TestPlatformServer_GetProjectDeletion_TruncatesAnOversizedLastError(t *testing.T) {
	// Arrange
	states := &fakeProjectStates{projects: map[string]projectrepo.Project{testProjectUUID: {ID: testProjectUUID, State: projectrepo.StateDeleting}}}
	tasks := &fakeDeletionTaskLister{tasks: map[string][]projectrepo.DeletionTask{testProjectUUID: {
		{ProjectID: testProjectUUID, ServiceName: "build", State: projectrepo.TaskFailed, LastError: strings.Repeat("x", 100_000)},
	}}}
	srv := newDeletionStatusServer(t, states, tasks, &fakeServiceRegistry{services: []project.RegisteredService{{Name: "build"}}})
	req := withHeaders(&projectv1.GetProjectDeletionRequest{ProjectId: testProjectUUID}, operatorHeaders())

	// Act
	resp, err := srv.GetProjectDeletion(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("GetProjectDeletion: %v", err)
	}
	if got := len(resp.GetTasks()[0].GetLastError()); got > project.MaxDeletionFailureReasonBytes {
		t.Fatalf("last_error is %d bytes, want <= %d", got, project.MaxDeletionFailureReasonBytes)
	}
}

func TestPlatformServer_GetProjectDeletion_ReportsEachDeletionState(t *testing.T) {
	requestedAt := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		state projectrepo.ProjectState
		want  projectv1.ProjectState
	}{
		{projectrepo.StateDeleteRequested, projectv1.ProjectState_PROJECT_STATE_DELETE_REQUESTED},
		{projectrepo.StateDeleting, projectv1.ProjectState_PROJECT_STATE_DELETING},
		{projectrepo.StateDeleted, projectv1.ProjectState_PROJECT_STATE_DELETED},
	}
	for _, tc := range tests {
		t.Run(string(tc.state), func(t *testing.T) {
			// Arrange
			states := &fakeProjectStates{projects: map[string]projectrepo.Project{testProjectUUID: {ID: testProjectUUID, State: tc.state, DeleteRequestedAt: &requestedAt}}}
			srv := newDeletionStatusServer(t, states, &fakeDeletionTaskLister{}, &fakeServiceRegistry{})
			req := withHeaders(&projectv1.GetProjectDeletionRequest{ProjectId: testProjectUUID}, operatorHeaders())

			// Act
			resp, err := srv.GetProjectDeletion(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			if err != nil {
				t.Fatalf("GetProjectDeletion: %v", err)
			}
			if resp.GetState() != tc.want || len(resp.GetTasks()) != 0 || len(resp.GetEdges()) != 0 {
				t.Fatalf("response = %v, want state %v and no tasks or edges", resp, tc.want)
			}
		})
	}
}
