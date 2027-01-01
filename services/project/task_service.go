package project

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/requestid"
)

// Task expiry rules (ADR-0157). A Task deletes what it owns when it expires, so
// every Task has an expiry and none lives longer than MaxTaskLifetime.
const (
	DefaultTaskTTL  = 24 * time.Hour
	MinTaskTTL      = 5 * time.Minute
	MaxTaskLifetime = 7 * 24 * time.Hour

	maxTaskDescriptionBytes = 1024
	defaultTaskPageSize     = 50
	maxTaskPageSize         = 200
)

// ErrInvalidTask marks a request that breaks a Task rule; its message says which.
var ErrInvalidTask = errors.New("project: invalid task")

// taskRepo is the subset of *projectrepo.TaskRepository TaskService needs.
type taskRepo interface {
	Create(ctx context.Context, n projectrepo.NewTask) (projectrepo.Task, error)
	Get(ctx context.Context, id string) (projectrepo.Task, error)
	ListByProject(ctx context.Context, projectID, afterID string, limit int) ([]projectrepo.Task, error)
	Extend(ctx context.Context, id string, expire time.Time) (projectrepo.Task, error)
	BeginClose(ctx context.Context, id string) error
}

// TaskSpec is what a caller asks CreateTask for. A zero TTL means the default.
type TaskSpec struct {
	ProjectID    string
	ParentTaskID string
	Description  string
	CreatedBy    string
	ClientID     string
	TTL          time.Duration
	// RequestID makes the create safe to retry: the Task's id is derived from it.
	RequestID string
}

// TaskService applies the Task rules on top of the repository. The cleanup
// itself is TaskSweeper's.
type TaskService struct {
	tasks taskRepo
	now   func() time.Time
}

// TaskServiceOption configures a TaskService.
type TaskServiceOption func(*TaskService)

// WithTaskClock replaces the clock expiry times are computed from.
func WithTaskClock(now func() time.Time) TaskServiceOption {
	return func(s *TaskService) { s.now = now }
}

func NewTaskService(tasks taskRepo, opts ...TaskServiceOption) *TaskService {
	s := &TaskService{tasks: tasks, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// CreateTask creates a Task. A child Task never outlives its parent: the
// default expiry stops at the parent's, and asking for longer is refused.
func (s *TaskService) CreateTask(ctx context.Context, spec TaskSpec) (projectrepo.Task, error) {
	if strings.TrimSpace(spec.Description) == "" {
		return projectrepo.Task{}, fmt.Errorf("%w: description must not be empty", ErrInvalidTask)
	}
	if len(spec.Description) > maxTaskDescriptionBytes {
		return projectrepo.Task{}, fmt.Errorf("%w: description must be at most %d bytes", ErrInvalidTask, maxTaskDescriptionBytes)
	}
	if spec.TTL != 0 && (spec.TTL < MinTaskTTL || spec.TTL > MaxTaskLifetime) {
		return projectrepo.Task{}, fmt.Errorf("%w: ttl_seconds must be between %d and %d", ErrInvalidTask, int(MinTaskTTL.Seconds()), int(MaxTaskLifetime.Seconds()))
	}
	if len(spec.RequestID) > requestid.MaxLength {
		return projectrepo.Task{}, fmt.Errorf("%w: request_id must be at most %d characters", ErrInvalidTask, requestid.MaxLength)
	}
	ttl := spec.TTL
	if ttl == 0 {
		ttl = DefaultTaskTTL
	}
	expire := s.now().Add(ttl)
	if spec.ParentTaskID != "" {
		parent, err := s.openParent(ctx, spec.ProjectID, spec.ParentTaskID)
		if err != nil {
			return projectrepo.Task{}, err
		}
		if expire.After(parent.ExpireTime) {
			if spec.TTL != 0 {
				return projectrepo.Task{}, fmt.Errorf("%w: a child task cannot outlive its parent, which expires at %s", ErrInvalidTask, parent.ExpireTime.UTC().Format(time.RFC3339))
			}
			expire = parent.ExpireTime
		}
	}
	var id string
	if spec.RequestID != "" {
		id = requestid.UUID("task", spec.ProjectID, spec.CreatedBy, spec.ClientID, spec.RequestID)
	}
	task, err := s.tasks.Create(ctx, projectrepo.NewTask{
		ID: id, ProjectID: spec.ProjectID, ParentTaskID: spec.ParentTaskID, Description: spec.Description,
		CreatedBy: spec.CreatedBy, ClientID: spec.ClientID, ExpireTime: expire,
	})
	if errors.Is(err, projectrepo.ErrTaskExists) {
		return s.tasks.Get(ctx, id)
	}
	return task, err
}

// openParent returns the parent Task if it is an open one of projectID. A
// parent of another Project is reported like a closed one.
func (s *TaskService) openParent(ctx context.Context, projectID, id string) (projectrepo.Task, error) {
	parent, err := s.tasks.Get(ctx, id)
	if errors.Is(err, projectrepo.ErrNotFound) {
		return projectrepo.Task{}, projectrepo.ErrTaskNotOpen
	}
	if err != nil {
		return projectrepo.Task{}, err
	}
	if parent.ProjectID != projectID || parent.State != projectrepo.TaskActive || !parent.ExpireTime.After(s.now()) {
		return projectrepo.Task{}, projectrepo.ErrTaskNotOpen
	}
	return parent, nil
}

func (s *TaskService) GetTask(ctx context.Context, id string) (projectrepo.Task, error) {
	return s.tasks.Get(ctx, id)
}

// ListTasks returns one page of the Project's Tasks, newest first. The page
// token is the id of the last Task of the previous page.
func (s *TaskService) ListTasks(ctx context.Context, projectID string, pageSize int, pageToken string) ([]projectrepo.Task, string, error) {
	if pageSize <= 0 {
		pageSize = defaultTaskPageSize
	}
	pageSize = min(pageSize, maxTaskPageSize)
	tasks, err := s.tasks.ListByProject(ctx, projectID, pageToken, pageSize+1)
	if err != nil {
		return nil, "", err
	}
	if len(tasks) == 0 && pageToken != "" {
		// The token is the previous page's last Task. If it has been purged since,
		// the page is empty because the cursor is gone, not because the list ended.
		if _, err := s.tasks.Get(ctx, pageToken); errors.Is(err, projectrepo.ErrNotFound) {
			return nil, "", fmt.Errorf("%w: the page_token is no longer valid; list again without it", ErrInvalidTask)
		}
	}
	if len(tasks) <= pageSize {
		return tasks, "", nil
	}
	return tasks[:pageSize], tasks[pageSize-1].ID, nil
}

// ExtendTask moves an open Task's expiry to ttl from now. It only ever moves it
// later (an earlier expiry would delete without CloseTask's confirmation), and
// never past MaxTaskLifetime from creation or the parent's expiry.
func (s *TaskService) ExtendTask(ctx context.Context, id string, ttl time.Duration) (projectrepo.Task, error) {
	task, err := s.tasks.Get(ctx, id)
	if err != nil {
		return projectrepo.Task{}, err
	}
	expire := s.now().Add(ttl)
	if !expire.After(task.ExpireTime) {
		return projectrepo.Task{}, fmt.Errorf("%w: a task's expiry can only be moved later; it expires at %s", ErrInvalidTask, task.ExpireTime.UTC().Format(time.RFC3339))
	}
	if limit := task.CreatedAt.Add(MaxTaskLifetime); expire.After(limit) {
		return projectrepo.Task{}, fmt.Errorf("%w: a task lives at most 7 days; this one can be extended until %s", ErrInvalidTask, limit.UTC().Format(time.RFC3339))
	}
	if task.ParentTaskID != "" {
		parent, err := s.openParent(ctx, task.ProjectID, task.ParentTaskID)
		if err != nil {
			return projectrepo.Task{}, err
		}
		if expire.After(parent.ExpireTime) {
			return projectrepo.Task{}, fmt.Errorf("%w: a child task cannot outlive its parent, which expires at %s", ErrInvalidTask, parent.ExpireTime.UTC().Format(time.RFC3339))
		}
	}
	return s.tasks.Extend(ctx, id, expire)
}

// CloseTask starts closing the Task and its children and returns it. Closing a
// Task that is already closing retries its cleanup at once.
func (s *TaskService) CloseTask(ctx context.Context, id string) (projectrepo.Task, error) {
	if err := s.tasks.BeginClose(ctx, id); err != nil {
		return projectrepo.Task{}, err
	}
	return s.tasks.Get(ctx, id)
}
