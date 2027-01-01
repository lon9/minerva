package project_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

type fakeTaskHook struct {
	// clusters are the cluster IDs the calls named.
	clusters []string
	calls    []string
	done     bool
	err      error
}

func (f *fakeTaskHook) OnTaskClosed(_ context.Context, _, taskID, clusterID string) (bool, error) {
	f.clusters = append(f.clusters, clusterID)
	f.calls = append(f.calls, taskID)
	return f.done, f.err
}

func sweepWithHook(t *testing.T, hook *fakeTaskHook, envs *fakeOwnedEnvironments) *fakeSweepStore {
	t.Helper()
	store := &fakeSweepStore{fakeTaskRepo: newFakeTaskRepo(), closable: []projectrepo.Task{closing("t1")}}
	sweeper := project.NewTaskSweeper(project.TaskSweeperDeps{
		Tasks: store, Environments: envs, Deleter: envs, Locker: fakeLocker{},
		AfterEnvironments: hook, Now: func() time.Time { return taskNow },
	})
	_ = sweeper.Tick(context.Background())
	return store
}

func TestTaskSweeper_ClosesTheTaskOnceItsResourcesAreGone(t *testing.T) {
	hook := &fakeTaskHook{done: true}

	store := sweepWithHook(t, hook, &fakeOwnedEnvironments{})

	if !slices.Equal(hook.calls, []string{"t1"}) || !slices.Equal(store.marked, []string{"t1"}) {
		t.Fatalf("hook = %v, marked = %v", hook.calls, store.marked)
	}
}

func TestTaskSweeper_WaitsWhileResourcesAreStillBeingDeleted(t *testing.T) {
	store := sweepWithHook(t, &fakeTaskHook{done: false}, &fakeOwnedEnvironments{})

	if len(store.marked) != 0 || len(store.failures) != 0 {
		t.Fatalf("marked = %v, failures = %v, want neither", store.marked, store.failures)
	}
}

func TestTaskSweeper_ShowsWhyAServiceRefusedToDeleteResources(t *testing.T) {
	store := sweepWithHook(t, &fakeTaskHook{err: &project.DeletionRefusedError{Reason: "topic a has a subscription"}}, &fakeOwnedEnvironments{})

	if len(store.failures) != 1 || !store.failures[0].blocked || store.failures[0].message != "resources were not deleted: topic a has a subscription" {
		t.Fatalf("failures = %+v", store.failures)
	}
}

func TestTaskSweeper_KeepsResourcesWhileAnEnvironmentRemains(t *testing.T) {
	hook := &fakeTaskHook{done: true}
	envs := &fakeOwnedEnvironments{
		byTask:  map[string][]projectrepo.Environment{"t1": {{ID: "e1"}}},
		failing: map[string]error{"e1": errors.New("unreachable")},
	}

	sweepWithHook(t, hook, envs)

	if len(hook.calls) != 0 {
		t.Fatalf("hook = %v, want no call", hook.calls)
	}
}

func TestPlatformServer_CheckTaskOpen(t *testing.T) {
	const projectID = "p1"
	open := openTask("t1", taskNow, time.Hour)
	expired := openTask("t2", taskNow.Add(-time.Hour), time.Minute)
	closingTask := openTask("t3", taskNow, time.Hour)
	closingTask.State = projectrepo.TaskClosing
	repo := newFakeTaskRepo()
	for _, task := range []projectrepo.Task{open, expired, closingTask} {
		repo.tasks[task.ID] = task
	}
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{},
		project.WithTaskReader(repo, func() time.Time { return taskNow }))
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	cases := []struct {
		name, project, task string
		want                connect.Code
	}{
		{"an open task", open.ProjectID, "t1", 0},
		{"a task past its expiry", projectID, "t2", connect.CodeFailedPrecondition},
		{"a closing task", projectID, "t3", connect.CodeFailedPrecondition},
		{"another project's task", "p2", "t1", connect.CodeFailedPrecondition},
		{"no such task", projectID, "t9", connect.CodeFailedPrecondition},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &projectv1.CheckTaskOpenRequest{ProjectId: tc.project, TaskId: tc.task}
			for k, v := range trustedSystemServiceHeaders {
				connecttest.Header(req).Set(k, v)
			}

			_, err := srv.CheckTaskOpen(connecttest.WithRequest(t, context.Background(), req))

			if tc.want == 0 && err != nil || tc.want != 0 && connect.CodeOf(err) != tc.want {
				t.Fatalf("err = %v, want code %v", err, tc.want)
			}
		})
	}
}

func TestTaskSweeper_AFailingEarlierServiceDoesNotHoldBackTheLaterOnes(t *testing.T) {
	store := &fakeSweepStore{fakeTaskRepo: newFakeTaskRepo(), closable: []projectrepo.Task{closing("t1")}}
	after := &fakeTaskHook{done: true}
	sweeper := project.NewTaskSweeper(project.TaskSweeperDeps{
		Tasks: store, Environments: &fakeOwnedEnvironments{}, Deleter: &fakeOwnedEnvironments{}, Locker: fakeLocker{},
		BeforeEnvironments: &fakeTaskHook{err: errors.New("unreachable")}, AfterEnvironments: after,
		Now: func() time.Time { return taskNow },
	})

	_ = sweeper.Tick(context.Background())

	if len(after.calls) != 1 || len(store.marked) != 0 {
		t.Fatalf("after = %v, marked = %v", after.calls, store.marked)
	}
}

func TestTaskSweeper_TellsTheServicesTheTasksCluster(t *testing.T) {
	// Arrange
	task := closing("t1")
	task.ClusterID = "c1"
	hook := &fakeTaskHook{done: true}
	store := &fakeSweepStore{fakeTaskRepo: newFakeTaskRepo(), closable: []projectrepo.Task{task}}
	sweeper := project.NewTaskSweeper(project.TaskSweeperDeps{
		Tasks: store, Environments: &fakeOwnedEnvironments{}, Deleter: &fakeOwnedEnvironments{}, Locker: fakeLocker{},
		AfterEnvironments: hook, Now: func() time.Time { return taskNow },
	})

	// Act
	err := sweeper.Tick(context.Background())

	// Assert
	if err != nil || !slices.Equal(hook.clusters, []string{"c1"}) {
		t.Fatalf("clusters = %v, err = %v", hook.clusters, err)
	}
}
