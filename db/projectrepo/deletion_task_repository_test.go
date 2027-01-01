package projectrepo_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func newDeletingProject(t *testing.T, projects *projectrepo.ProjectRepository, name string) string {
	t.Helper()
	p, err := projects.Create(context.Background(), name, "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	return p.ID
}

func TestDeletionTaskRepository_EnsureTasksInsertsPendingRowsAndIsIdempotent(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projectID := newDeletingProject(t, projectrepo.NewProjectRepository(pool), "app")
	tasks := projectrepo.NewDeletionTaskRepository(pool)

	// Act: ensure, mutate one task, ensure again with an extra service.
	if err := tasks.EnsureTasks(ctx, projectID, []string{"iam", "build"}); err != nil {
		t.Fatalf("EnsureTasks: %v", err)
	}
	if err := tasks.UpdateTask(ctx, projectID, "build", projectrepo.TaskDone, 2, ""); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if err := tasks.EnsureTasks(ctx, projectID, []string{"iam", "build", "release"}); err != nil {
		t.Fatalf("EnsureTasks (again): %v", err)
	}
	got, err := tasks.ListTasks(ctx, projectID)

	// Assert: ordered by service_name; existing progress is kept; the new service is PENDING.
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if len(got) != 3 || got[0].ServiceName != "build" || got[1].ServiceName != "iam" || got[2].ServiceName != "release" {
		t.Fatalf("tasks = %+v, want build, iam, release", got)
	}
	if got[0].State != projectrepo.TaskDone || got[0].Attempts != 2 {
		t.Errorf("build = %+v, want DONE attempts=2 kept across a repeated EnsureTasks", got[0])
	}
	if got[1].State != projectrepo.TaskPending || got[2].State != projectrepo.TaskPending {
		t.Errorf("iam=%s release=%s, want PENDING", got[1].State, got[2].State)
	}
}

func TestDeletionTaskRepository_ListTasksReturnsOnlyTheRequestedProjectsTasks(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	a, b := newDeletingProject(t, projects, "a"), newDeletingProject(t, projects, "b")
	tasks := projectrepo.NewDeletionTaskRepository(pool)
	_ = tasks.EnsureTasks(ctx, a, []string{"iam"})
	_ = tasks.EnsureTasks(ctx, b, []string{"iam", "build"})

	got, err := tasks.ListTasks(ctx, a)

	if err != nil || len(got) != 1 || got[0].ProjectID != a {
		t.Fatalf("ListTasks(a) = %+v, %v; want only a's iam task", got, err)
	}
}

func TestDeletionTaskRepository_UpdateTaskRecordsStateAttemptsErrorAndStampsUpdatedAt(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projectID := newDeletingProject(t, projectrepo.NewProjectRepository(pool), "app")
	tasks := projectrepo.NewDeletionTaskRepository(pool)
	_ = tasks.EnsureTasks(ctx, projectID, []string{"build"})
	before, _ := tasks.ListTasks(ctx, projectID)

	// Act
	err := tasks.UpdateTask(ctx, projectID, "build", projectrepo.TaskFailed, 5, "bucket purge refused")

	// Assert
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	after, _ := tasks.ListTasks(ctx, projectID)
	got := after[0]
	if got.State != projectrepo.TaskFailed || got.Attempts != 5 || got.LastError != "bucket purge refused" {
		t.Fatalf("task = %+v, want FAILED attempts=5 last_error set", got)
	}
	if !got.UpdatedAt.After(before[0].UpdatedAt) {
		t.Errorf("updated_at %v did not advance past %v", got.UpdatedAt, before[0].UpdatedAt)
	}
}

func TestDeletionTaskRepository_UpdateTaskReturnsErrNotFoundForAMissingTask(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projectID := newDeletingProject(t, projectrepo.NewProjectRepository(pool), "app")
	tasks := projectrepo.NewDeletionTaskRepository(pool)

	err := tasks.UpdateTask(ctx, projectID, "ghost", projectrepo.TaskDone, 0, "")

	if !errors.Is(err, projectrepo.ErrNotFound) {
		t.Fatalf("UpdateTask = %v, want ErrNotFound", err)
	}
}

func TestDeletionTaskRepository_RejectsAnUnknownState(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projectID := newDeletingProject(t, projectrepo.NewProjectRepository(pool), "app")
	tasks := projectrepo.NewDeletionTaskRepository(pool)
	_ = tasks.EnsureTasks(ctx, projectID, []string{"build"})

	err := tasks.UpdateTask(ctx, projectID, "build", projectrepo.TaskState("BOGUS"), 0, "")

	if err == nil {
		t.Fatal("UpdateTask accepted an unknown state; the CHECK constraint must reject it")
	}
}

func TestPostgresDeletionLocker_OnlyOneHolderAtATimeAndReleaseFreesIt(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	first, second := projectrepo.NewDeletionLocker(pool), projectrepo.NewDeletionLocker(pool)

	// Act / Assert
	release, ok, err := first.TryLock(ctx)
	if err != nil || !ok {
		t.Fatalf("first TryLock = ok %v, err %v; want acquired", ok, err)
	}
	if _, ok, err := second.TryLock(ctx); err != nil || ok {
		t.Fatalf("second TryLock while held = ok %v, err %v; want not acquired", ok, err)
	}
	release()
	release2, ok, err := second.TryLock(ctx)
	if err != nil || !ok {
		t.Fatalf("TryLock after release = ok %v, err %v; want acquired", ok, err)
	}
	release2()
}

func TestDeletionTaskRepository_RetryFailedTaskResetsOnlyAFailedTask(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projectID := newDeletingProject(t, projectrepo.NewProjectRepository(pool), "app")
	tasks := projectrepo.NewDeletionTaskRepository(pool)
	if err := tasks.EnsureTasks(ctx, projectID, []string{"build", "iam"}); err != nil {
		t.Fatalf("EnsureTasks: %v", err)
	}
	if err := tasks.UpdateTask(ctx, projectID, "build", projectrepo.TaskFailed, 5, "boom"); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	// Act
	retryErr := tasks.RetryFailedTask(ctx, projectID, "build")
	notFailedErr := tasks.RetryFailedTask(ctx, projectID, "iam")
	missingErr := tasks.RetryFailedTask(ctx, projectID, "nope")
	got, err := tasks.ListTasks(ctx, projectID)

	// Assert
	if err != nil || retryErr != nil {
		t.Fatalf("ListTasks err=%v, RetryFailedTask err=%v", err, retryErr)
	}
	if got[0].ServiceName != "build" || got[0].State != projectrepo.TaskPending || got[0].Attempts != 0 || got[0].LastError != "" {
		t.Errorf("build = %+v, want PENDING attempts=0 last_error cleared", got[0])
	}
	if !errors.Is(notFailedErr, projectrepo.ErrTaskNotFailed) {
		t.Errorf("retry of a PENDING task = %v, want ErrTaskNotFailed", notFailedErr)
	}
	if !errors.Is(missingErr, projectrepo.ErrNotFound) {
		t.Errorf("retry of a missing task = %v, want ErrNotFound", missingErr)
	}
}

func TestDeletionTaskRepository_SkipFailedTaskMarksOnlyAFailedTaskSkippedAndKeepsItsErrorAndWhoSkipped(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projectID := newDeletingProject(t, projectrepo.NewProjectRepository(pool), "app")
	tasks := projectrepo.NewDeletionTaskRepository(pool)
	if err := tasks.EnsureTasks(ctx, projectID, []string{"build", "iam"}); err != nil {
		t.Fatalf("EnsureTasks: %v", err)
	}
	if err := tasks.UpdateTask(ctx, projectID, "build", projectrepo.TaskFailed, 5, "boom"); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	// Act
	skipErr := tasks.SkipFailedTask(ctx, projectID, "build", "operator-1", "bucket already gone")
	notFailedErr := tasks.SkipFailedTask(ctx, projectID, "iam", "operator-1", "x")
	missingErr := tasks.SkipFailedTask(ctx, projectID, "nope", "operator-1", "x")
	got, err := tasks.ListTasks(ctx, projectID)

	// Assert
	if err != nil || skipErr != nil {
		t.Fatalf("ListTasks err=%v, SkipFailedTask err=%v", err, skipErr)
	}
	if got[0].State != projectrepo.TaskSkipped || got[0].LastError != "boom" || got[0].Attempts != 5 {
		t.Errorf("build = %+v, want SKIPPED with the failure history kept", got[0])
	}
	if got[0].SkippedBy != "operator-1" || got[0].SkipReason != "bucket already gone" {
		t.Errorf("build skipped_by/skip_reason = %q/%q, want operator-1/bucket already gone", got[0].SkippedBy, got[0].SkipReason)
	}
	if got[1].SkippedBy != "" || got[1].SkipReason != "" {
		t.Errorf("iam (not skipped) skipped_by/skip_reason = %q/%q, want empty", got[1].SkippedBy, got[1].SkipReason)
	}
	if !errors.Is(notFailedErr, projectrepo.ErrTaskNotFailed) || !errors.Is(missingErr, projectrepo.ErrNotFound) {
		t.Errorf("notFailed=%v missing=%v", notFailedErr, missingErr)
	}
}

func TestProjectRepository_ListDeletionsCountsTasksPerStateAndPaginates(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	tasks := projectrepo.NewDeletionTaskRepository(pool)

	active := newDeletingProject(t, projects, "active")
	requested := newDeletingProject(t, projects, "requested")
	deleting := newDeletingProject(t, projects, "deleting")
	if err := projects.RequestDeletion(ctx, requested, time.Now()); err != nil {
		t.Fatalf("RequestDeletion: %v", err)
	}
	if err := projects.RequestDeletion(ctx, deleting, time.Now()); err != nil {
		t.Fatalf("RequestDeletion: %v", err)
	}
	if err := projects.MarkDeleting(ctx, deleting); err != nil {
		t.Fatalf("MarkDeleting: %v", err)
	}
	if err := tasks.EnsureTasks(ctx, deleting, []string{"build", "iam", "registry", "release"}); err != nil {
		t.Fatalf("EnsureTasks: %v", err)
	}
	for svc, st := range map[string]projectrepo.TaskState{"build": projectrepo.TaskFailed, "iam": projectrepo.TaskDone, "registry": projectrepo.TaskDone} {
		if err := tasks.UpdateTask(ctx, deleting, svc, st, 1, ""); err != nil {
			t.Fatalf("UpdateTask: %v", err)
		}
	}
	both := []projectrepo.ProjectState{projectrepo.StateDeleteRequested, projectrepo.StateDeleting}

	// Act
	all, next, err := projects.ListDeletions(ctx, both, 10, "")
	onlyDeleting, _, errFiltered := projects.ListDeletions(ctx, []projectrepo.ProjectState{projectrepo.StateDeleting}, 10, "")
	first, token, errFirst := projects.ListDeletions(ctx, both, 1, "")
	second, tokenEnd, errSecond := projects.ListDeletions(ctx, both, 1, token)

	// Assert
	if err != nil || errFiltered != nil || errFirst != nil || errSecond != nil {
		t.Fatalf("ListDeletions errors: %v %v %v %v", err, errFiltered, errFirst, errSecond)
	}
	if len(all) != 2 || next != "" {
		t.Fatalf("all = %+v next=%q, want the two non-ACTIVE projects and no next page (ACTIVE %s excluded)", all, next, active)
	}
	byID := map[string]projectrepo.DeletionSummary{}
	for _, s := range all {
		byID[s.ID] = s
	}
	if got := byID[deleting].Counts; got != (projectrepo.TaskCounts{Pending: 1, Done: 2, Failed: 1}) {
		t.Errorf("deleting counts = %+v, want pending=1 done=2 failed=1", got)
	}
	if got := byID[requested].Counts; got != (projectrepo.TaskCounts{}) {
		t.Errorf("requested counts = %+v, want all zero (no tasks yet)", got)
	}
	if byID[requested].Name != "requested" || byID[requested].State != projectrepo.StateDeleteRequested || byID[requested].DeleteRequestedAt == nil {
		t.Errorf("requested summary = %+v", byID[requested])
	}
	if len(onlyDeleting) != 1 || onlyDeleting[0].ID != deleting {
		t.Errorf("state filter = %+v, want only the DELETING project", onlyDeleting)
	}
	if len(first) != 1 || token == "" || len(second) != 1 || second[0].ID == first[0].ID {
		t.Errorf("pagination: first=%+v token=%q second=%+v", first, token, second)
	}
	if tokenEnd != "" {
		t.Errorf("last page token = %q, want empty (2 projects, page size 1, no third page)", tokenEnd)
	}
}

func TestProjectRepository_ListDeletionsRejectsAMalformedPageToken(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)

	// Act
	_, _, err := projects.ListDeletions(context.Background(), []projectrepo.ProjectState{projectrepo.StateDeleting}, 10, "not-a-uuid")

	// Assert
	if !errors.Is(err, projectrepo.ErrInvalidPageToken) {
		t.Fatalf("err = %v, want ErrInvalidPageToken", err)
	}
}

func TestDeletionTaskRepository_InProgressSinceIsStampedOnceAndClearedOnAnyOtherState(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projectID := newDeletingProject(t, projectrepo.NewProjectRepository(pool), "app")
	tasks := projectrepo.NewDeletionTaskRepository(pool)
	if err := tasks.EnsureTasks(ctx, projectID, []string{"build"}); err != nil {
		t.Fatalf("EnsureTasks: %v", err)
	}
	since := func() *time.Time {
		t.Helper()
		got, err := tasks.ListTasks(ctx, projectID)
		if err != nil || len(got) != 1 {
			t.Fatalf("ListTasks = %v, %v", got, err)
		}
		return got[0].InProgressSince
	}

	// Act / Assert: first IN_PROGRESS stamps it, polling again keeps the first stamp.
	if since() != nil {
		t.Fatal("PENDING task has InProgressSince set")
	}
	if err := tasks.UpdateTask(ctx, projectID, "build", projectrepo.TaskInProgress, 0, ""); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	first := since()
	if first == nil {
		t.Fatal("IN_PROGRESS task has no InProgressSince")
	}
	if err := tasks.UpdateTask(ctx, projectID, "build", projectrepo.TaskInProgress, 0, ""); err != nil {
		t.Fatalf("UpdateTask (again): %v", err)
	}
	if again := since(); again == nil || !again.Equal(*first) {
		t.Fatalf("InProgressSince = %v after another poll, want unchanged %v", again, first)
	}
	if err := tasks.UpdateTask(ctx, projectID, "build", projectrepo.TaskFailed, 5, "x"); err != nil {
		t.Fatalf("UpdateTask (failed): %v", err)
	}
	if since() != nil {
		t.Fatal("FAILED task keeps InProgressSince")
	}
}
