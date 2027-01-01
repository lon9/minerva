package project_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/services/project"
)

var taskNow = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)

type fakeTaskRepo struct {
	tasks    map[string]projectrepo.Task
	created  []projectrepo.NewTask
	extended map[string]time.Time
	closed   []string
}

func newFakeTaskRepo(tasks ...projectrepo.Task) *fakeTaskRepo {
	f := &fakeTaskRepo{tasks: map[string]projectrepo.Task{}, extended: map[string]time.Time{}}
	for _, t := range tasks {
		f.tasks[t.ID] = t
	}
	return f
}

func (f *fakeTaskRepo) Create(_ context.Context, n projectrepo.NewTask) (projectrepo.Task, error) {
	f.created = append(f.created, n)
	return projectrepo.Task{ID: "new", ProjectID: n.ProjectID, ParentTaskID: n.ParentTaskID, ExpireTime: n.ExpireTime, State: projectrepo.TaskActive}, nil
}

func (f *fakeTaskRepo) Get(_ context.Context, id string) (projectrepo.Task, error) {
	t, ok := f.tasks[id]
	if !ok {
		return projectrepo.Task{}, projectrepo.ErrNotFound
	}
	return t, nil
}

func (f *fakeTaskRepo) ListByProject(_ context.Context, _, _ string, limit int) ([]projectrepo.Task, error) {
	var out []projectrepo.Task
	for _, t := range f.tasks {
		if len(out) < limit {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeTaskRepo) Extend(_ context.Context, id string, expire time.Time) (projectrepo.Task, error) {
	f.extended[id] = expire
	t := f.tasks[id]
	t.ExpireTime = expire
	return t, nil
}

func (f *fakeTaskRepo) BeginClose(_ context.Context, id string) error {
	f.closed = append(f.closed, id)
	t := f.tasks[id]
	t.State = projectrepo.TaskClosing
	f.tasks[id] = t
	return nil
}

func newTaskService(repo *fakeTaskRepo) *project.TaskService {
	return project.NewTaskService(repo, project.WithTaskClock(func() time.Time { return taskNow }))
}

func openTask(id string, created time.Time, ttl time.Duration) projectrepo.Task {
	return projectrepo.Task{ID: id, ProjectID: "p1", State: projectrepo.TaskActive, CreatedAt: created, ExpireTime: created.Add(ttl)}
}

func TestTaskService_Create_AppliesTheExpiryRules(t *testing.T) {
	parent := openTask("parent", taskNow, time.Hour)
	tests := map[string]struct {
		parent  string
		ttl     time.Duration
		want    time.Duration
		wantErr bool
	}{
		"default is 24 hours":               {want: 24 * time.Hour},
		"the longest allowed":               {ttl: 7 * 24 * time.Hour, want: 7 * 24 * time.Hour},
		"the shortest allowed":              {ttl: 5 * time.Minute, want: 5 * time.Minute},
		"longer than 7 days":                {ttl: 7*24*time.Hour + time.Second, wantErr: true},
		"shorter than 5 minutes":            {ttl: time.Minute, wantErr: true},
		"negative":                          {ttl: -time.Hour, wantErr: true},
		"a child's default stops at parent": {parent: "parent", want: time.Hour},
		"a child asking to outlive parent":  {parent: "parent", ttl: 2 * time.Hour, wantErr: true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			repo := newFakeTaskRepo(parent)

			// Act
			_, err := newTaskService(repo).CreateTask(context.Background(), project.TaskSpec{
				ProjectID: "p1", ParentTaskID: tc.parent, Description: "try it", CreatedBy: "u1", TTL: tc.ttl,
			})

			// Assert
			if tc.wantErr {
				if !errors.Is(err, project.ErrInvalidTask) {
					t.Fatalf("err = %v, want ErrInvalidTask", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("CreateTask: %v", err)
			}
			if got := repo.created[0].ExpireTime.Sub(taskNow); got != tc.want {
				t.Fatalf("expires in %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTaskService_Create_RefusesABlankOrOversizedDescriptionAndAForeignParent(t *testing.T) {
	foreign := openTask("other", taskNow, time.Hour)
	foreign.ProjectID = "p2"
	for name, spec := range map[string]project.TaskSpec{
		"blank":    {ProjectID: "p1", Description: "  "},
		"too long": {ProjectID: "p1", Description: string(make([]byte, 1025))},
	} {
		if _, err := newTaskService(newFakeTaskRepo()).CreateTask(context.Background(), spec); !errors.Is(err, project.ErrInvalidTask) {
			t.Errorf("%s: err = %v, want ErrInvalidTask", name, err)
		}
	}
	_, err := newTaskService(newFakeTaskRepo(foreign)).CreateTask(context.Background(), project.TaskSpec{ProjectID: "p1", ParentTaskID: "other", Description: "d"})
	if !errors.Is(err, projectrepo.ErrTaskNotOpen) {
		t.Errorf("foreign parent: err = %v, want ErrTaskNotOpen", err)
	}
}

func TestTaskService_Extend_OnlyMovesLaterWithinTheCaps(t *testing.T) {
	parent := openTask("parent", taskNow, 2*time.Hour)
	child := openTask("child", taskNow, time.Hour)
	child.ParentTaskID = "parent"
	old := openTask("old", taskNow.Add(-6*24*time.Hour), 6*24*time.Hour+time.Hour)
	tests := map[string]struct {
		id      string
		ttl     time.Duration
		wantErr bool
	}{
		"later":                      {id: "child", ttl: 90 * time.Minute},
		"earlier":                    {id: "child", ttl: 30 * time.Minute, wantErr: true},
		"past the parent":            {id: "child", ttl: 3 * time.Hour, wantErr: true},
		"within 7 days of creation":  {id: "old", ttl: 24 * time.Hour},
		"past 7 days from creation":  {id: "old", ttl: 24*time.Hour + time.Second, wantErr: true},
		"a zero ttl is not a change": {id: "child", ttl: 0, wantErr: true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			repo := newFakeTaskRepo(parent, child, old)

			_, err := newTaskService(repo).ExtendTask(context.Background(), tc.id, tc.ttl)

			if tc.wantErr {
				if !errors.Is(err, project.ErrInvalidTask) {
					t.Fatalf("err = %v, want ErrInvalidTask", err)
				}
				if len(repo.extended) != 0 {
					t.Fatalf("extended despite the refusal: %v", repo.extended)
				}
				return
			}
			if err != nil || !repo.extended[tc.id].Equal(taskNow.Add(tc.ttl)) {
				t.Fatalf("extended = %v, %v", repo.extended, err)
			}
		})
	}
}

func TestTaskService_List_RefusesAPageTokenOfARemovedTask(t *testing.T) {
	// Arrange: the last Task of the previous page has been purged since.
	service := newTaskService(newFakeTaskRepo())

	// Act
	_, _, err := service.ListTasks(context.Background(), "11111111-1111-1111-1111-111111111111", 10, "gone")

	// Assert: an empty page would silently end the listing early.
	if !errors.Is(err, project.ErrInvalidTask) {
		t.Fatalf("err = %v, want ErrInvalidTask", err)
	}
}
