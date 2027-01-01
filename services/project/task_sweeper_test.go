package project_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/platformevents/platformeventstest"
	"github.com/lon9/minerva/services/project"
)

type fakeSweepStore struct {
	*fakeTaskRepo
	expired  []projectrepo.Task
	closable []projectrepo.Task
	failures []sweepFailure
	marked   []string
	notDone  map[string]bool
	cutoff   time.Time
	expiring []projectrepo.Task
	claimErr error

	withClient []projectrepo.Task
}

func (f *fakeSweepStore) ListActiveWithClient(context.Context) ([]projectrepo.Task, error) {
	return f.withClient, nil
}

type sweepFailure struct {
	id, message string
	blocked     bool
	nextAt      time.Time
}

func (f *fakeSweepStore) ClaimExpiryWarnings(context.Context, time.Time) ([]projectrepo.Task, error) {
	return f.expiring, f.claimErr
}
func (f *fakeSweepStore) CloseOrphans(context.Context) error { return nil }
func (f *fakeSweepStore) ListExpired(context.Context, time.Time) ([]projectrepo.Task, error) {
	return f.expired, nil
}
func (f *fakeSweepStore) ListClosable(context.Context, time.Time) ([]projectrepo.Task, error) {
	return f.closable, nil
}
func (f *fakeSweepStore) RecordCleanupFailure(_ context.Context, id, message string, blocked bool, nextAt time.Time) error {
	f.failures = append(f.failures, sweepFailure{id, message, blocked, nextAt})
	return nil
}
func (f *fakeSweepStore) PurgeClosed(_ context.Context, closedBefore time.Time) error {
	f.cutoff = closedBefore
	return nil
}
func (f *fakeSweepStore) MarkClosed(_ context.Context, id string) error {
	if f.notDone[id] {
		return projectrepo.ErrInvalidState
	}
	f.marked = append(f.marked, id)
	return nil
}

type fakeOwnedEnvironments struct {
	byTask  map[string][]projectrepo.Environment
	failing map[string]error
	deleted []string
}

func (f *fakeOwnedEnvironments) ListByTask(_ context.Context, taskID string) ([]projectrepo.Environment, error) {
	return f.byTask[taskID], nil
}

func (f *fakeOwnedEnvironments) DeleteEnvironment(_ context.Context, id string) error {
	if err := f.failing[id]; err != nil {
		return err
	}
	f.deleted = append(f.deleted, id)
	return nil
}

type fakeLocker struct{ held bool }

func (f fakeLocker) TryLock(context.Context) (func(), bool, error) {
	return func() {}, !f.held, nil
}

func newSweeper(store *fakeSweepStore, envs *fakeOwnedEnvironments, rec auditlog.Recorder, locker project.DeletionLocker) *project.TaskSweeper {
	return project.NewTaskSweeper(project.TaskSweeperDeps{
		Tasks: store, Environments: envs, Deleter: envs, Audit: rec, Locker: locker,
		Now: func() time.Time { return taskNow },
	})
}

func closing(id string) projectrepo.Task {
	return projectrepo.Task{ID: id, ProjectID: "11111111-1111-1111-1111-111111111111", State: projectrepo.TaskClosing}
}

func TestTaskSweeper_ClosesExpiredTasks(t *testing.T) {
	// Arrange
	store := &fakeSweepStore{fakeTaskRepo: newFakeTaskRepo(), expired: []projectrepo.Task{openTask("t1", taskNow.Add(-time.Hour), time.Minute)}}

	// Act
	err := newSweeper(store, &fakeOwnedEnvironments{}, nil, fakeLocker{}).Tick(context.Background())

	// Assert
	if err != nil || !slices.Equal(store.closed, []string{"t1"}) {
		t.Fatalf("closed = %v, %v", store.closed, err)
	}
}

func TestTaskSweeper_DeletesOwnedEnvironmentsThenMarksClosed(t *testing.T) {
	// Arrange
	store := &fakeSweepStore{fakeTaskRepo: newFakeTaskRepo(), closable: []projectrepo.Task{closing("t1")}}
	envs := &fakeOwnedEnvironments{byTask: map[string][]projectrepo.Environment{"t1": {{ID: "e1"}, {ID: "e2"}}}}
	rec := &fakeAuditRecorder{}

	// Act
	err := newSweeper(store, envs, rec, fakeLocker{}).Tick(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if !slices.Equal(envs.deleted, []string{"e1", "e2"}) || !slices.Equal(store.marked, []string{"t1"}) {
		t.Fatalf("deleted %v, marked %v", envs.deleted, store.marked)
	}
	var actions []string
	for _, e := range rec.Events {
		actions = append(actions, e.Action+" "+e.ResourceID)
	}
	want := []string{"project.environments.delete e1", "project.environments.delete e2", "project.tasks.closed t1"}
	if !slices.Equal(actions, want) {
		t.Fatalf("audit = %v, want %v", actions, want)
	}
}

func TestTaskSweeper_KeepsTheTaskWhenADeletionFails(t *testing.T) {
	// The shape DeleteEnvironment returns: the service's reason inside the call chain.
	refusal := fmt.Errorf("project: notify database of deleted environment e1: %w",
		&project.DeletionRefusedError{Reason: "database db1 has deletion protection"})
	tests := map[string]struct {
		err         error
		wantBlocked bool
		wantMessage string
	}{
		"a refusal is shown to the user": {refusal, true, "environment e1 was not deleted: database db1 has deletion protection"},
		"an internal error is not":       {errors.New("dial tcp 10.0.0.1: refused"), false, "deleting environment e1 failed; it will be retried"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			task := closing("t1")
			task.CleanupAttempts = 2
			store := &fakeSweepStore{fakeTaskRepo: newFakeTaskRepo(), closable: []projectrepo.Task{task}}
			envs := &fakeOwnedEnvironments{
				byTask:  map[string][]projectrepo.Environment{"t1": {{ID: "e1"}, {ID: "e2"}}},
				failing: map[string]error{"e1": tc.err},
			}

			// Act
			_ = newSweeper(store, envs, nil, fakeLocker{}).Tick(context.Background())

			// Assert: the other Environment still goes, the task waits and backs off.
			if !slices.Equal(envs.deleted, []string{"e2"}) || len(store.marked) != 0 {
				t.Fatalf("deleted %v, marked %v", envs.deleted, store.marked)
			}
			want := sweepFailure{"t1", tc.wantMessage, tc.wantBlocked, taskNow.Add(4 * time.Minute)}
			if len(store.failures) != 1 || store.failures[0] != want {
				t.Fatalf("failures = %+v, want %+v", store.failures, want)
			}
		})
	}
}

func TestTaskSweeper_TreatsAnAlreadyDeletedEnvironmentAsDoneAndWaitsForChildren(t *testing.T) {
	// Arrange
	store := &fakeSweepStore{
		fakeTaskRepo: newFakeTaskRepo(), closable: []projectrepo.Task{closing("parent"), closing("t2")},
		notDone: map[string]bool{"parent": true},
	}
	envs := &fakeOwnedEnvironments{
		byTask:  map[string][]projectrepo.Environment{"t2": {{ID: "gone"}}},
		failing: map[string]error{"gone": projectrepo.ErrNotFound},
	}

	// Act
	err := newSweeper(store, envs, nil, fakeLocker{}).Tick(context.Background())

	// Assert
	if err != nil || !slices.Equal(store.marked, []string{"t2"}) || len(store.failures) != 0 {
		t.Fatalf("marked %v, failures %v, err %v", store.marked, store.failures, err)
	}
}

func TestTaskSweeper_DoesNothingWithoutTheLock(t *testing.T) {
	store := &fakeSweepStore{fakeTaskRepo: newFakeTaskRepo(), expired: []projectrepo.Task{closing("t1")}}

	err := newSweeper(store, &fakeOwnedEnvironments{}, nil, fakeLocker{held: true}).Tick(context.Background())

	if err != nil || len(store.closed) != 0 {
		t.Fatalf("closed %v, err %v", store.closed, err)
	}
}

func TestTaskSweeper_PurgesTasksClosedFor90Days(t *testing.T) {
	// Arrange
	store := &fakeSweepStore{fakeTaskRepo: newFakeTaskRepo()}
	rec := &fakeAuditRecorder{}

	// Act
	err := newSweeper(store, &fakeOwnedEnvironments{}, rec, fakeLocker{}).Tick(context.Background())

	// Assert: the removal is housekeeping and records nothing.
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if want := taskNow.Add(-90 * 24 * time.Hour); !store.cutoff.Equal(want) {
		t.Fatalf("cutoff = %v, want %v", store.cutoff, want)
	}
	if len(rec.Events) != 0 {
		t.Fatalf("audit = %+v, want none", rec.Events)
	}
}

func TestTaskSweeper_NotifiesTheCreatorBeforeExpiry(t *testing.T) {
	// Arrange
	task := projectrepo.Task{
		ID: "t1", ProjectID: "11111111-1111-1111-1111-111111111111", CreatedBy: "user-1",
		Description: strings.Repeat("d", 1000), ExpireTime: taskNow.Add(30 * time.Minute),
	}
	store := &fakeSweepStore{fakeTaskRepo: newFakeTaskRepo(), expiring: []projectrepo.Task{task}}
	notifications := &platformeventstest.Recorder{}
	sweeper := project.NewTaskSweeper(project.TaskSweeperDeps{
		Tasks: store, Environments: &fakeOwnedEnvironments{}, Locker: fakeLocker{},
		Notifications: notifications, Now: func() time.Time { return taskNow },
	})

	// Act
	err := sweeper.Tick(context.Background())

	// Assert
	if err != nil || len(notifications.Events) != 1 {
		t.Fatalf("events = %+v, %v; want one", notifications.Events, err)
	}
	got := notifications.Events[0]
	if got.EventType != "task.expiring" || got.Scope != platformevents.ScopePrincipal ||
		got.PrincipalID != "user-1" || got.Severity != platformevents.SeverityWarning {
		t.Fatalf("event = %+v", got)
	}
	var payload struct {
		ProjectID   string `json:"project_id"`
		TaskID      string `json:"task_id"`
		Description string `json:"description"`
		ExpireTime  string `json:"expire_time"`
	}
	if err := json.Unmarshal([]byte(got.Payload), &payload); err != nil {
		t.Fatalf("payload %q: %v", got.Payload, err)
	}
	if payload.ProjectID != task.ProjectID || payload.TaskID != "t1" || len(payload.Description) > 256 ||
		payload.ExpireTime != task.ExpireTime.UTC().Format(time.RFC3339) {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestTaskSweeper_AFailedWarningClaimDoesNotStopTheCleanup(t *testing.T) {
	// Arrange
	store := &fakeSweepStore{fakeTaskRepo: newFakeTaskRepo(), claimErr: errors.New("boom"), closable: []projectrepo.Task{closing("t1")}}

	// Act
	err := newSweeper(store, &fakeOwnedEnvironments{}, nil, fakeLocker{}).Tick(context.Background())

	// Assert
	if err == nil || !slices.Equal(store.marked, []string{"t1"}) {
		t.Fatalf("err = %v, marked = %v", err, store.marked)
	}
}
