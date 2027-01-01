package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/svcgraph"
)

// Project deletion cascade tuning (ADR-0074). The grace period is a code
// constant that operations can adjust; retries back off exponentially.
const (
	DeletionGracePeriod = 30 * 24 * time.Hour
	MaxDeletionAttempts = 5
	// MaxDeletionInProgress bounds how long one service may keep answering
	// IN_PROGRESS (e.g. a Namespace stuck Terminating): past it the task is
	// FAILED and alerts, so a stuck cascade is no longer silent.
	MaxDeletionInProgress = 6 * time.Hour
	deletionBackoffBase   = time.Minute
	deletionBackoffCap    = time.Hour

	notificationEventTypeProjectDeleting       = "project.deleting"
	notificationEventTypeProjectDeletionFailed = "project.deletion_failed"

	// MaxDeletionFailureReasonBytes bounds the service-supplied failure reason
	// wherever it is kept or shown: the task row, the project.deletion_failed
	// payload (see maxNotificationNameBytes) and GetProjectDeletion.
	MaxDeletionFailureReasonBytes = 512
)

// TaskState and DeletionTask are project_deletion_tasks' state and row
// (ADR-0074 Decision 2 and addendum d), defined next to their repository.
type (
	TaskState    = projectrepo.TaskState
	DeletionTask = projectrepo.DeletionTask
)

const (
	TaskPending    = projectrepo.TaskPending
	TaskInProgress = projectrepo.TaskInProgress
	TaskDone       = projectrepo.TaskDone
	TaskFailed     = projectrepo.TaskFailed
	TaskSkipped    = projectrepo.TaskSkipped
)

// DeletionStatus is a service's answer to OnProjectDeleted.
type DeletionStatus string

const (
	DeletionDone       DeletionStatus = "DONE"
	DeletionInProgress DeletionStatus = "IN_PROGRESS"
	DeletionFailed     DeletionStatus = "FAILED"
)

// DeletionResult is OnProjectDeleted's response; Reason is set when Failed.
type DeletionResult struct {
	Status DeletionStatus
	Reason string
}

// ProjectDeleter calls a service's idempotent ServiceOperatorService.
// OnProjectDeleted at endpoint (ADR-0075 Decision 3). A repeated call doubles
// as polling.
type ProjectDeleter interface {
	OnProjectDeleted(ctx context.Context, endpoint, projectID, clusterID string) (DeletionResult, error)
}

// deletionProjectStore is the subset of *projectrepo.ProjectRepository the
// cascade needs, plus ListDeleting.
type deletionProjectStore interface {
	ListDeletionExpired(ctx context.Context, cutoff time.Time) ([]projectrepo.Project, error)
	ListDeleting(ctx context.Context) ([]projectrepo.Project, error)
	MarkDeleting(ctx context.Context, id string) error
	MarkDeleted(ctx context.Context, id string) error
}

// deletionTaskStore is project_deletion_tasks.
type deletionTaskStore interface {
	// EnsureTasks idempotently inserts a PENDING task per service.
	EnsureTasks(ctx context.Context, projectID string, services []string) error
	ListTasks(ctx context.Context, projectID string) ([]DeletionTask, error)
	// UpdateTask records a task's new state and stamps updated_at.
	UpdateTask(ctx context.Context, projectID, serviceName string, state TaskState, attempts int, lastError string) error
}

// DeletionLocker makes the driver loop single-instance (ADR-0074 Decision 2:
// a Postgres advisory lock). TryLock returns ok=false when another instance
// holds it.
type DeletionLocker interface {
	TryLock(ctx context.Context) (release func(), ok bool, err error)
}

// DeletionCascadeDeps are the collaborators of a DeletionCascade.
type DeletionCascadeDeps struct {
	Projects    deletionProjectStore
	Tasks       deletionTaskStore
	Registry    ServiceRegistry
	Enablements usedServiceLister
	Deleter     ProjectDeleter
	Events      platformevents.Recorder
	// Audit records the cascade's own transitions (grace-period expiry and
	// completion), which no caller triggers. nil discards them.
	Audit  auditlog.Recorder
	Locker DeletionLocker
	Now    func() time.Time
	// Meter reports the stuck-deletion gauges (OPS-11); nil uses the global minerva.project meter.
	Meter metric.Meter
}

// DeletionCascade is the forward-only saga behind Project deletion (ADR-0074):
// it detects expired grace periods, snapshots the destination services when a
// Project enters DELETING, runs OnProjectDeleted stage by stage in reverse
// dependency order, and tombstones the Project once every task is terminal.
type DeletionCascade struct {
	DeletionCascadeDeps
	failedTasks  metric.Int64Gauge
	oldestActive metric.Float64Gauge
}

// Gauges that make a stalled Project deletion visible without anyone running `deletions list`
// (OPS-11). Both are recorded on every Tick, including 0, so "healthy" differs from "not reporting".
const (
	metricDeletionFailedTasks  = "minerva.project.deletion.failed_tasks"
	metricDeletionOldestActive = "minerva.project.deletion.oldest_in_progress_seconds"
)

func NewDeletionCascade(deps DeletionCascadeDeps) *DeletionCascade {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.Events == nil {
		deps.Events = platformevents.Discard
	}
	if deps.Audit == nil {
		deps.Audit = auditlog.Discard
	}
	if deps.Meter == nil {
		deps.Meter = otel.Meter("minerva.project")
	}
	c := &DeletionCascade{DeletionCascadeDeps: deps}
	// A failed instrument registration only loses the metric; deletion must not depend on it.
	c.failedTasks, _ = deps.Meter.Int64Gauge(metricDeletionFailedTasks,
		metric.WithDescription("FAILED deletion tasks of Projects in DELETING; each needs an operator (retry or skip)"))
	c.oldestActive, _ = deps.Meter.Float64Gauge(metricDeletionOldestActive,
		metric.WithUnit("s"),
		metric.WithDescription("Longest time a deletion task has answered IN_PROGRESS in its current run"))
	return c
}

// Tick runs one pass of the driver loop. It does nothing when another
// instance holds the lock. Errors on one project do not stop the others.
func (c *DeletionCascade) Tick(ctx context.Context) error {
	release, ok, err := c.Locker.TryLock(ctx)
	if err != nil {
		return fmt.Errorf("project: deletion cascade lock: %w", err)
	}
	if !ok {
		return nil
	}
	defer release()

	errs := []error{c.startExpired(ctx)}
	deleting, err := c.Projects.ListDeleting(ctx)
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("project: list deleting projects: %w", err))...)
	}
	for _, p := range deleting {
		errs = append(errs, c.drive(ctx, p))
	}
	errs = append(errs, c.observe(ctx))
	return errors.Join(errs...)
}

// observe records the stuck-deletion gauges from the tasks of the Projects still DELETING after
// this pass.
func (c *DeletionCascade) observe(ctx context.Context) error {
	deleting, err := c.Projects.ListDeleting(ctx)
	if err != nil {
		return fmt.Errorf("project: list deleting projects for metrics: %w", err)
	}
	var failed int64
	var oldest time.Duration
	now := c.Now()
	for _, p := range deleting {
		tasks, err := c.Tasks.ListTasks(ctx, p.ID)
		if err != nil {
			return fmt.Errorf("project: list deletion tasks of %s for metrics: %w", p.ID, err)
		}
		for _, t := range tasks {
			switch {
			case t.State == TaskFailed:
				failed++
			case t.State == TaskInProgress && t.InProgressSince != nil:
				oldest = max(oldest, now.Sub(*t.InProgressSince))
			}
		}
	}
	if c.failedTasks != nil {
		c.failedTasks.Record(ctx, failed)
	}
	if c.oldestActive != nil {
		c.oldestActive.Record(ctx, oldest.Seconds())
	}
	return nil
}

// Run ticks every interval until ctx is cancelled. A failed Tick is logged and
// the loop carries on: everything it does is idempotent, so the next tick
// simply retries. A nil logger uses slog.Default().
func (c *DeletionCascade) Run(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := c.Tick(ctx); err != nil && ctx.Err() == nil {
			logger.Error("project deletion cascade tick failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// startExpired moves projects whose grace period has ended to DELETING and
// announces it before the cascade begins (ADR-0074 addendum c) - while their
// RoleBindings still resolve the notification recipients.
func (c *DeletionCascade) startExpired(ctx context.Context) error {
	expired, err := c.Projects.ListDeletionExpired(ctx, c.Now().Add(-DeletionGracePeriod))
	if err != nil {
		return fmt.Errorf("project: list expired deletion requests: %w", err)
	}
	var errs []error
	for _, p := range expired {
		if err := c.Projects.MarkDeleting(ctx, p.ID); err != nil {
			// A concurrent UndeleteProject wins the race: not an error.
			if !errors.Is(err, projectrepo.ErrInvalidState) {
				errs = append(errs, fmt.Errorf("project: start deleting %s: %w", p.ID, err))
			}
			continue
		}
		c.Events.Record(ctx, platformevents.Event{
			EventType: notificationEventTypeProjectDeleting,
			Scope:     platformevents.ScopeProject,
			Severity:  platformevents.SeverityWarning,
			ProjectID: p.ID,
		})
		c.recordAudit(ctx, auditActionProjectDeletionStarted, p.ID)
	}
	return errors.Join(errs...)
}

// recordAudit records a cascade transition. No caller triggers it, so the
// actor is the Project Service itself.
func (c *DeletionCascade) recordAudit(ctx context.Context, action, projectID string) {
	c.Audit.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    auditlog.ActorServiceAccount,
		ActorID:      auditSystemActorID,
		Action:       action,
		ResourceType: auditResourceProject,
		ResourceID:   projectID,
		Outcome:      auditlog.OutcomeSuccess,
	})
}

// drive advances one DELETING project by at most one stage.
func (c *DeletionCascade) drive(ctx context.Context, p projectrepo.Project) error {
	projectID := p.ID
	registered, err := c.Registry.ListRegisteredServices(ctx)
	if err != nil {
		return err
	}
	destinations, err := c.snapshot(ctx, projectID, registered)
	if err != nil {
		return err
	}
	if err := c.Tasks.EnsureTasks(ctx, projectID, destinations); err != nil {
		return fmt.Errorf("project: ensure deletion tasks for %s: %w", projectID, err)
	}
	tasks, err := c.Tasks.ListTasks(ctx, projectID)
	if err != nil {
		return fmt.Errorf("project: list deletion tasks for %s: %w", projectID, err)
	}

	if err := c.runCurrentStage(ctx, p, registered, tasks); err != nil {
		return err
	}
	return c.finishIfComplete(ctx, projectID)
}

// snapshot returns the services to clean up: those that handle project
// deletion and are ALWAYS_ON or were ever enabled for this project - disabling a
// service keeps its data (ADR-0076 Decision 5) - plus the CLEANUP dependency
// targets of those. The latter is how Application's OnProjectDeleted - which
// removes the Environments - still runs for a Project that only used Function or
// Build and never enabled Application.
func (c *DeletionCascade) snapshot(ctx context.Context, projectID string, registered []RegisteredService) ([]string, error) {
	usedNames, err := c.Enablements.ListEverEnabled(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("project: list used services for %s: %w", projectID, err)
	}
	used := make(map[string]bool, len(usedNames))
	for _, name := range usedNames {
		used[name] = true
	}
	// A service the Project used but no longer registered cannot be called, so
	// its resources would be left behind by a tombstone. Hold the Project in DELETING
	// until the service is registered again (INV-12, fail closed).
	knownServices := make(map[string]bool, len(registered))
	for _, r := range registered {
		knownServices[r.Name] = true
	}
	var unregistered []string
	for _, name := range usedNames {
		if !knownServices[name] {
			unregistered = append(unregistered, name)
		}
	}
	if len(unregistered) > 0 {
		sort.Strings(unregistered)
		return nil, fmt.Errorf("project: %s has used services that are no longer registered (%s); deletion is held until they are registered again", projectID, strings.Join(unregistered, ", "))
	}
	cleanupTargets := make(map[string]bool)
	for _, r := range registered {
		if !used[r.Name] {
			continue
		}
		for _, edge := range r.DependsOn {
			if edge.Kind == svcgraph.Cleanup {
				cleanupTargets[edge.To] = true
			}
		}
	}
	var names []string
	for _, r := range registered {
		if r.HandlesProjectDeletion && (!r.OptIn || used[r.Name] || cleanupTargets[r.Name]) {
			names = append(names, r.Name)
		}
	}
	return names, nil
}

// runCurrentStage finds the first stage (dependents before dependencies) that
// still has non-terminal tasks and calls its due tasks in parallel. A FAILED
// task in that stage holds every later stage back.
func (c *DeletionCascade) runCurrentStage(ctx context.Context, p projectrepo.Project, registered []RegisteredService, tasks []DeletionTask) error {
	byName := make(map[string]DeletionTask, len(tasks))
	names := make([]string, 0, len(tasks))
	for _, t := range tasks {
		byName[t.ServiceName] = t
		names = append(names, t.ServiceName)
	}
	graph := make(svcgraph.Graph, len(registered))
	endpoints := make(map[string]string, len(registered))
	for _, r := range registered {
		graph[r.Name] = r.DependsOn
		endpoints[r.Name] = r.Endpoint
	}
	stages, err := graph.DeletionStages(names)
	if err != nil {
		return fmt.Errorf("project: order deletion stages for %s: %w", p.ID, err)
	}

	for _, stage := range stages {
		var due []DeletionTask
		pending := false
		for _, name := range stage {
			t := byName[name]
			if t.State.Terminal() {
				continue
			}
			pending = true
			if t.State != TaskFailed && c.due(t) {
				due = append(due, t)
			}
		}
		if !pending {
			continue
		}
		return c.callAll(ctx, p, endpoints, due)
	}
	return nil
}

// due reports whether a task may be called now: IN_PROGRESS tasks are polled
// on every tick; a PENDING task that failed before waits out its backoff.
func (c *DeletionCascade) due(t DeletionTask) bool {
	if t.State == TaskInProgress || t.Attempts == 0 {
		return true
	}
	return !c.Now().Before(t.UpdatedAt.Add(deletionBackoff(t.Attempts)))
}

func deletionBackoff(attempts int) time.Duration {
	d := deletionBackoffBase
	for i := 1; i < attempts && d < deletionBackoffCap; i++ {
		d *= 2
	}
	if d > deletionBackoffCap {
		d = deletionBackoffCap
	}
	return d
}

func (c *DeletionCascade) callAll(ctx context.Context, p projectrepo.Project, endpoints map[string]string, due []DeletionTask) error {
	var wg sync.WaitGroup
	errs := make([]error, len(due))
	for i, t := range due {
		wg.Go(func() {
			errs[i] = c.callOne(ctx, p, endpoints[t.ServiceName], t)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// callOne calls one service and records the outcome in its task row.
func (c *DeletionCascade) callOne(ctx context.Context, p projectrepo.Project, endpoint string, t DeletionTask) error {
	projectID := p.ID
	result, err := c.Deleter.OnProjectDeleted(ctx, endpoint, projectID, p.ClusterID)
	switch {
	case err != nil:
		return c.recordFailure(ctx, projectID, t, err.Error())
	case result.Status == DeletionDone:
		return c.Tasks.UpdateTask(ctx, projectID, t.ServiceName, TaskDone, t.Attempts, "")
	case result.Status == DeletionInProgress:
		if t.InProgressSince != nil && c.Now().Sub(*t.InProgressSince) > MaxDeletionInProgress {
			reason := fmt.Sprintf("still IN_PROGRESS after %s", MaxDeletionInProgress)
			return c.failTask(ctx, projectID, t, MaxDeletionAttempts, reason)
		}
		return c.Tasks.UpdateTask(ctx, projectID, t.ServiceName, TaskInProgress, 0, "")
	default:
		reason := result.Reason
		if reason == "" {
			reason = fmt.Sprintf("service answered %q", result.Status)
		}
		return c.recordFailure(ctx, projectID, t, reason)
	}
}

// recordFailure counts a failed attempt: the task stays PENDING (retried after
// a backoff) until MaxDeletionAttempts, then becomes FAILED and needs an
// operator to retry or skip it.
func (c *DeletionCascade) recordFailure(ctx context.Context, projectID string, t DeletionTask, reason string) error {
	reason = truncateUTF8(reason, MaxDeletionFailureReasonBytes)
	attempts := t.Attempts + 1
	if attempts >= MaxDeletionAttempts {
		return c.failTask(ctx, projectID, t, attempts, reason)
	}
	return c.Tasks.UpdateTask(ctx, projectID, t.ServiceName, TaskPending, attempts, reason)
}

// failTask moves a task to FAILED and alerts once (FAILED tasks are not called
// again).
func (c *DeletionCascade) failTask(ctx context.Context, projectID string, t DeletionTask, attempts int, reason string) error {
	reason = truncateUTF8(reason, MaxDeletionFailureReasonBytes)
	if err := c.Tasks.UpdateTask(ctx, projectID, t.ServiceName, TaskFailed, attempts, reason); err != nil {
		return err
	}
	c.recordDeletionFailed(ctx, projectID, t.ServiceName, reason)
	return nil
}

// recordDeletionFailed alerts the Project's recipients that a service's
// deletion task needs an operator. It fires once, on the transition to FAILED:
// FAILED tasks are not called again. The Project's RoleBindings still resolve
// recipients because IAM is the last stage and cannot run while this task fails.
func (c *DeletionCascade) recordDeletionFailed(ctx context.Context, projectID, serviceName, reason string) {
	payload, err := json.Marshal(struct {
		ServiceName string `json:"service_name"`
		Reason      string `json:"reason"`
	}{serviceName, truncateUTF8(reason, MaxDeletionFailureReasonBytes)})
	if err != nil {
		slog.Error("project: encode deletion failure payload", "project_id", projectID, "service", serviceName, "error", err)
		return
	}
	c.Events.Record(ctx, platformevents.Event{
		EventType: notificationEventTypeProjectDeletionFailed,
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityError,
		ProjectID: projectID,
		Payload:   string(payload),
	})
}

// finishIfComplete tombstones the project once every task is DONE or SKIPPED
// (vacuously true for a project with no destination services).
func (c *DeletionCascade) finishIfComplete(ctx context.Context, projectID string) error {
	tasks, err := c.Tasks.ListTasks(ctx, projectID)
	if err != nil {
		return fmt.Errorf("project: list deletion tasks for %s: %w", projectID, err)
	}
	for _, t := range tasks {
		if !t.State.Terminal() {
			return nil
		}
	}
	if err := c.Projects.MarkDeleted(ctx, projectID); err != nil {
		return fmt.Errorf("project: mark %s deleted: %w", projectID, err)
	}
	c.recordAudit(ctx, auditActionProjectDeleted, projectID)
	return nil
}
