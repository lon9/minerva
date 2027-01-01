package projectrepo_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func TestTaskRepository_LifecycleAndOwnership(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)
	tasks := projectrepo.NewTaskRepository(pool)
	proj, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	newTask := func(parent string, ttl time.Duration) projectrepo.Task {
		t.Helper()
		task, err := tasks.Create(ctx, projectrepo.NewTask{ProjectID: proj.ID, ParentTaskID: parent, Description: "d", CreatedBy: "user-1", ExpireTime: time.Now().Add(ttl)})
		if err != nil {
			t.Fatalf("create task: %v", err)
		}
		return task
	}

	// A child never outlives its parent.
	parent := newTask("", time.Hour)
	// A task carries its Project's cluster, on a create and on a read.
	if read, err := tasks.Get(ctx, parent.ID); err != nil || proj.ClusterID == "" || parent.ClusterID != proj.ClusterID || read.ClusterID != proj.ClusterID {
		t.Fatalf("cluster ids: created=%q read=%q, %v; want %q", parent.ClusterID, read.ClusterID, err, proj.ClusterID)
	}
	child := newTask(parent.ID, 48*time.Hour)
	if !child.ExpireTime.Equal(parent.ExpireTime) {
		t.Fatalf("child expires %v, want the parent's %v", child.ExpireTime, parent.ExpireTime)
	}

	// An owned Environment records its task.
	owned, err := environments.CreateOwned(ctx, proj.ID, child.ID, "scratch", nil)
	if err != nil || owned.TaskID != child.ID {
		t.Fatalf("CreateOwned = %+v, %v; want task %s", owned, err, child.ID)
	}
	plain, err := environments.Create(ctx, proj.ID, "production", nil)
	if err != nil || plain.TaskID != "" {
		t.Fatalf("Create = %+v, %v; want no task", plain, err)
	}

	// Extend only moves later.
	if _, err := tasks.Extend(ctx, parent.ID, parent.ExpireTime.Add(-time.Minute)); !errors.Is(err, projectrepo.ErrTaskNotOpen) {
		t.Fatalf("shortening: err = %v, want ErrTaskNotOpen", err)
	}

	// Closing the parent closes the child, and no new Environment can join.
	if err := tasks.BeginClose(ctx, parent.ID); err != nil {
		t.Fatalf("BeginClose: %v", err)
	}
	got, err := tasks.Get(ctx, child.ID)
	if err != nil || got.State != projectrepo.TaskClosing {
		t.Fatalf("child = %+v, %v; want CLOSING", got, err)
	}
	if _, err := environments.CreateOwned(ctx, proj.ID, child.ID, "late", nil); !errors.Is(err, projectrepo.ErrTaskNotOpen) {
		t.Fatalf("CreateOwned in a closing task: err = %v, want ErrTaskNotOpen", err)
	}

	// Neither closes while it owns an Environment or an open child.
	for _, id := range []string{child.ID, parent.ID} {
		if err := tasks.MarkClosed(ctx, id); !errors.Is(err, projectrepo.ErrInvalidState) {
			t.Fatalf("MarkClosed(%s) = %v, want ErrInvalidState", id, err)
		}
	}
	owns, err := environments.ListByTask(ctx, child.ID)
	if err != nil || len(owns) != 1 || owns[0].ID != owned.ID {
		t.Fatalf("ListByTask = %+v, %v", owns, err)
	}
	if err := environments.Delete(ctx, owned.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	for _, id := range []string{child.ID, parent.ID} {
		if err := tasks.MarkClosed(ctx, id); err != nil {
			t.Fatalf("MarkClosed(%s): %v", id, err)
		}
	}
}

func TestTaskRepository_SweeperQueries(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	tasks := projectrepo.NewTaskRepository(pool)
	proj, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	var ids []string
	for range 3 {
		task, err := tasks.Create(ctx, projectrepo.NewTask{ProjectID: proj.ID, Description: "d", CreatedBy: "u", ExpireTime: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatalf("create task: %v", err)
		}
		ids = append(ids, task.ID)
	}

	// Act / Assert: pages newest first.
	first, err := tasks.ListByProject(ctx, proj.ID, "", 2)
	if err != nil || len(first) != 2 || first[0].ID != ids[2] {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	rest, err := tasks.ListByProject(ctx, proj.ID, first[1].ID, 2)
	if err != nil || len(rest) != 1 || rest[0].ID != ids[0] {
		t.Fatalf("second page = %+v, %v", rest, err)
	}

	// Expiry is judged against the given time.
	if expired, err := tasks.ListExpired(ctx, time.Now()); err != nil || len(expired) != 0 {
		t.Fatalf("expired now = %+v, %v", expired, err)
	}
	if expired, err := tasks.ListExpired(ctx, time.Now().Add(2*time.Hour)); err != nil || len(expired) != 3 {
		t.Fatalf("expired later = %d, %v", len(expired), err)
	}

	// A recorded failure delays the next attempt until its time.
	if err := tasks.BeginClose(ctx, ids[0]); err != nil {
		t.Fatalf("BeginClose: %v", err)
	}
	next := time.Now().Add(time.Hour)
	if err := tasks.RecordCleanupFailure(ctx, ids[0], "refused", true, next); err != nil {
		t.Fatalf("RecordCleanupFailure: %v", err)
	}
	if due, err := tasks.ListClosable(ctx, time.Now()); err != nil || len(due) != 0 {
		t.Fatalf("due now = %+v, %v", due, err)
	}
	due, err := tasks.ListClosable(ctx, next.Add(time.Second))
	if err != nil || len(due) != 1 || due[0].CleanupAttempts != 1 || !due[0].CleanupBlocked {
		t.Fatalf("due later = %+v, %v", due, err)
	}

	// Closing again retries at once, so the old refusal is no longer reported.
	if err := tasks.BeginClose(ctx, ids[0]); err != nil {
		t.Fatalf("BeginClose again: %v", err)
	}
	if got, err := tasks.Get(ctx, ids[0]); err != nil || got.CleanupBlocked || got.CleanupMessage != "" {
		t.Fatalf("after closing again = blocked %v, message %q, %v", got.CleanupBlocked, got.CleanupMessage, err)
	}

	// A Project pending deletion is left alone.
	if err := projects.RequestDeletion(ctx, proj.ID, time.Now()); err != nil {
		t.Fatalf("RequestDeletion: %v", err)
	}
	if expired, err := tasks.ListExpired(ctx, time.Now().Add(2*time.Hour)); err != nil || len(expired) != 0 {
		t.Fatalf("expired in a deleting project = %+v, %v", expired, err)
	}
}

func TestTaskRepository_PurgeClosedRemovesChildrenBeforeParents(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	proj, err := projectrepo.NewProjectRepository(pool).Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	tasks := projectrepo.NewTaskRepository(pool)
	newTask := func(parent string) projectrepo.Task {
		t.Helper()
		task, err := tasks.Create(ctx, projectrepo.NewTask{ProjectID: proj.ID, ParentTaskID: parent, Description: "d", CreatedBy: "user-1", ExpireTime: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatalf("create task: %v", err)
		}
		return task
	}
	parent := newTask("")
	child := newTask(parent.ID)
	open := newTask("")
	if err := tasks.BeginClose(ctx, parent.ID); err != nil {
		t.Fatalf("BeginClose: %v", err)
	}
	for _, id := range []string{child.ID, parent.ID} {
		if err := tasks.MarkClosed(ctx, id); err != nil {
			t.Fatalf("MarkClosed(%s): %v", id, err)
		}
	}
	purge := func(closedBefore time.Time) {
		t.Helper()
		if err := tasks.PurgeClosed(ctx, closedBefore); err != nil {
			t.Fatalf("PurgeClosed: %v", err)
		}
	}
	exists := func(id string) bool {
		t.Helper()
		_, err := tasks.Get(ctx, id)
		if err != nil && !errors.Is(err, projectrepo.ErrNotFound) {
			t.Fatalf("Get(%s): %v", id, err)
		}
		return err == nil
	}

	// Act and assert: nothing closed that recently goes.
	purge(time.Now().Add(-time.Hour))
	if !exists(child.ID) || !exists(parent.ID) {
		t.Fatal("a task was removed before the retention passed")
	}
	// The parent stays while its child's row exists, so the parent_task_id
	// cascade never removes a task that was not itself due.
	later := time.Now().Add(time.Hour)
	purge(later)
	if exists(child.ID) || !exists(parent.ID) {
		t.Fatal("the first pass must remove the child only")
	}
	purge(later)
	if exists(parent.ID) {
		t.Fatal("the second pass must remove the parent")
	}
	if _, err := tasks.Get(ctx, open.ID); err != nil {
		t.Fatalf("open task: %v", err)
	}
}

func TestTaskRepository_ClaimExpiryWarnings(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	tasks := projectrepo.NewTaskRepository(pool)
	proj, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	newTask := func(ttl time.Duration) projectrepo.Task {
		t.Helper()
		task, err := tasks.Create(ctx, projectrepo.NewTask{ProjectID: proj.ID, Description: "d", CreatedBy: "user-1", ExpireTime: time.Now().Add(ttl)})
		if err != nil {
			t.Fatalf("create task: %v", err)
		}
		return task
	}
	claim := func(at time.Time) []string {
		t.Helper()
		claimed, err := tasks.ClaimExpiryWarnings(ctx, at)
		if err != nil {
			t.Fatalf("ClaimExpiryWarnings: %v", err)
		}
		var ids []string
		for _, c := range claimed {
			ids = append(ids, c.ID)
		}
		return ids
	}
	long := newTask(5 * time.Hour)
	newTask(30 * time.Minute) // already within the lead when created: never warned
	closed := newTask(5 * time.Hour)
	if err := tasks.BeginClose(ctx, closed.ID); err != nil {
		t.Fatalf("BeginClose: %v", err)
	}

	// Act and assert: nothing before the lead time.
	if got := claim(time.Now()); len(got) != 0 {
		t.Fatalf("early claim = %v, want none", got)
	}
	// The long task is claimed once; the short and the closing ones never.
	at := long.ExpireTime.Add(-30 * time.Minute)
	if got := claim(at); !slices.Equal(got, []string{long.ID}) {
		t.Fatalf("claim = %v, want %s", got, long.ID)
	}
	if got := claim(at); len(got) != 0 {
		t.Fatalf("second claim = %v, want none", got)
	}
	// Extending arms the warning again.
	extended, err := tasks.Extend(ctx, long.ID, long.ExpireTime.Add(10*time.Hour))
	if err != nil {
		t.Fatalf("Extend: %v", err)
	}
	if got := claim(extended.ExpireTime.Add(-30 * time.Minute)); !slices.Equal(got, []string{long.ID}) {
		t.Fatalf("claim after extend = %v, want %s", got, long.ID)
	}
}

func TestTaskRepository_ClaimExpiryWarnings_SkipsExpired(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	tasks := projectrepo.NewTaskRepository(pool)
	proj, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	task, err := tasks.Create(ctx, projectrepo.NewTask{ProjectID: proj.ID, Description: "d", CreatedBy: "user-1", ExpireTime: time.Now().Add(5 * time.Hour)})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	// Act: the sweeper was down past the expiry.
	claimed, err := tasks.ClaimExpiryWarnings(ctx, task.ExpireTime.Add(time.Minute))

	// Assert: it is deleted now, not warned about.
	if err != nil || len(claimed) != 0 {
		t.Fatalf("claim = %v, %v; want none", claimed, err)
	}
}

// The sweeper asks IAM about the agents of the Tasks this returns (ADR-0169).
func TestTaskRepository_ListActiveWithClient(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	r := projectrepo.NewTaskRepository(pool)
	proj, err := projectrepo.NewProjectRepository(pool).Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	create := func(clientID string) projectrepo.Task {
		task, err := r.Create(ctx, projectrepo.NewTask{
			ProjectID: proj.ID, Description: "d", CreatedBy: "u-1", ClientID: clientID, ExpireTime: time.Now().Add(time.Hour),
		})
		if err != nil {
			t.Fatalf("create task: %v", err)
		}
		return task
	}
	agent := create("c-1")
	create("")
	closed := create("c-2")
	if err := r.BeginClose(ctx, closed.ID); err != nil {
		t.Fatalf("BeginClose: %v", err)
	}

	got, err := r.ListActiveWithClient(ctx)

	if err != nil || len(got) != 1 || got[0].ID != agent.ID {
		t.Fatalf("ListActiveWithClient = %+v, %v; want only %s", got, err, agent.ID)
	}
}
