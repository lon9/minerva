package project

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/platformevents"
)

// environmentDeletionTimeout bounds one Environment's deletion, so that one
// unresponsive service does not stop the sweep.
const environmentDeletionTimeout = time.Minute

// TaskRetention is how long a CLOSED Task is kept before its row is removed.
const TaskRetention = 90 * 24 * time.Hour

// sweepTaskStore is the subset of *projectrepo.TaskRepository the sweeper needs.
type sweepTaskStore interface {
	CloseOrphans(ctx context.Context) error
	ListExpired(ctx context.Context, now time.Time) ([]projectrepo.Task, error)
	ClaimExpiryWarnings(ctx context.Context, now time.Time) ([]projectrepo.Task, error)
	BeginClose(ctx context.Context, id string) error
	ListClosable(ctx context.Context, now time.Time) ([]projectrepo.Task, error)
	RecordCleanupFailure(ctx context.Context, id, message string, blocked bool, nextAt time.Time) error
	MarkClosed(ctx context.Context, id string) error
	PurgeClosed(ctx context.Context, closedBefore time.Time) error
	ListActiveWithClient(ctx context.Context) ([]projectrepo.Task, error)
}

// taskEnvironments lists what a Task owns.
type taskEnvironments interface {
	ListByTask(ctx context.Context, taskID string) ([]projectrepo.Environment, error)
}

// environmentDeleter is *EnvironmentService's deletion, the same path as
// DeleteEnvironment, so the same hooks run and the same protections refuse.
type environmentDeleter interface {
	DeleteEnvironment(ctx context.Context, id string) error
}

// taskResourceHook deletes what a Task owns in the services (*TaskResourceHook).
// done is false while something is still being deleted; a
// *DeletionRefusedError says what a user has to change first.
type taskResourceHook interface {
	OnTaskClosed(ctx context.Context, projectID, taskID, clusterID string) (done bool, err error)
}

// TaskSweeperDeps are the collaborators of a TaskSweeper.
type TaskSweeperDeps struct {
	Tasks        sweepTaskStore
	Environments taskEnvironments
	Deleter      environmentDeleter
	// BeforeEnvironments and AfterEnvironments delete the Task's other
	// resources, on either side of its Environments. nil deletes none.
	BeforeEnvironments taskResourceHook
	AfterEnvironments  taskResourceHook
	// Audit records the deletions, which no caller triggers. nil discards them.
	Audit auditlog.Recorder
	// Notifications tells a Task's creator that it is about to expire. nil
	// discards the warnings.
	Notifications platformevents.Recorder
	Locker        DeletionLocker
	// Agents reports which MCP clients their Users removed, whose Tasks are
	// closed (ADR-0169). nil closes none.
	Agents revokedAgents
	Now    func() time.Time
}

// TaskSweeper warns about Tasks about to expire, closes expired Tasks and deletes what closing Tasks own
// (ADR-0157), then removes Tasks closed longer than TaskRetention.
type TaskSweeper struct {
	TaskSweeperDeps
}

func NewTaskSweeper(deps TaskSweeperDeps) *TaskSweeper {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.Audit == nil {
		deps.Audit = auditlog.Discard
	}
	if deps.Notifications == nil {
		deps.Notifications = platformevents.Discard
	}
	return &TaskSweeper{TaskSweeperDeps: deps}
}

// Tick runs one pass. It does nothing when another instance holds the lock. A
// failure on one Task does not stop the others.
func (s *TaskSweeper) Tick(ctx context.Context) error {
	release, ok, err := s.Locker.TryLock(ctx)
	if err != nil {
		return fmt.Errorf("project: task sweep lock: %w", err)
	}
	if !ok {
		return nil
	}
	defer release()

	expired, err := s.Tasks.ListExpired(ctx, s.Now())
	if err != nil {
		return fmt.Errorf("project: list expired tasks: %w", err)
	}
	var errs []error
	for _, t := range expired {
		if err := s.Tasks.BeginClose(ctx, t.ID); err != nil {
			errs = append(errs, err)
			continue
		}
		s.record(ctx, t.ProjectID, auditActionTaskExpired, auditResourceTask, t.ID)
	}
	if err := s.closeRemovedAgentsTasks(ctx); err != nil {
		errs = append(errs, err)
	}
	if err := s.Tasks.CloseOrphans(ctx); err != nil {
		errs = append(errs, err)
	}
	if err := s.warnExpiring(ctx); err != nil {
		errs = append(errs, err)
	}
	closable, err := s.Tasks.ListClosable(ctx, s.Now())
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("project: list closing tasks: %w", err))...)
	}
	for _, t := range closable {
		errs = append(errs, s.cleanUp(ctx, t))
	}
	if err := s.Tasks.PurgeClosed(ctx, s.Now().Add(-TaskRetention)); err != nil {
		errs = append(errs, fmt.Errorf("project: purge closed tasks: %w", err))
	}
	return errors.Join(errs...)
}

// warnExpiring publishes task.expiring to the creator of each Task whose
// warning is due. A warning is claimed before it is published, so a crash in
// between loses it (notification-service-design.md 3.2節) and never repeats it.
func (s *TaskSweeper) warnExpiring(ctx context.Context) error {
	tasks, err := s.Tasks.ClaimExpiryWarnings(ctx, s.Now())
	if err != nil {
		return fmt.Errorf("project: claim task expiry warnings: %w", err)
	}
	for _, t := range tasks {
		s.Notifications.Record(ctx, platformevents.Event{
			EventType:   notificationEventTypeTaskExpiring,
			Scope:       platformevents.ScopePrincipal,
			Severity:    platformevents.SeverityWarning,
			PrincipalID: t.CreatedBy,
			Payload:     taskExpiringPayload(t),
		})
	}
	return nil
}

// cleanUp deletes every Environment the Task owns and marks it CLOSED. What
// fails is kept on the Task and retried with a growing delay.
func (s *TaskSweeper) cleanUp(ctx context.Context, t projectrepo.Task) error {
	environments, err := s.Environments.ListByTask(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("project: list environments of task %s: %w", t.ID, err)
	}
	var failures []error
	message, blocked, waiting := "", false, false
	// A service's resources that route into an Environment go before it does.
	runHook := func(hook taskResourceHook) {
		if hook == nil {
			return
		}
		done, err := s.deleteResources(ctx, hook, t)
		if err == nil {
			waiting = waiting || !done
			return
		}
		failures = append(failures, fmt.Errorf("project: delete resources of task %s: %w", t.ID, err))
		var refused *DeletionRefusedError
		if errors.As(err, &refused) {
			message, blocked = truncateUTF8("resources were not deleted: "+refused.Reason, MaxDeletionFailureReasonBytes), true
		} else if !blocked {
			message = "deleting the task's resources failed; it will be retried"
		}
	}
	runHook(s.BeforeEnvironments)
	environmentsGone := true
	for _, e := range environments {
		err := s.delete(ctx, e.ID)
		switch {
		case err == nil:
			s.record(ctx, t.ProjectID, auditActionEnvironmentDelete, auditResourceEnvironment, e.ID)
		case errors.Is(err, projectrepo.ErrNotFound):
			// Deleted by hand in the meantime.
		default:
			environmentsGone = false
			failures = append(failures, fmt.Errorf("project: delete environment %s of task %s: %w", e.ID, t.ID, err))
			// Only a refusal is meant for the user; other errors name internals.
			var refused *DeletionRefusedError
			if errors.As(err, &refused) {
				reason := fmt.Sprintf("environment %s was not deleted: %s", e.ID, refused.Reason)
				message, blocked = truncateUTF8(reason, MaxDeletionFailureReasonBytes), true
			} else if !blocked {
				message = fmt.Sprintf("deleting environment %s failed; it will be retried", e.ID)
			}
		}
	}
	// What the Environments' workloads use goes once they are gone.
	if environmentsGone {
		runHook(s.AfterEnvironments)
	}
	if len(failures) > 0 {
		next := s.Now().Add(deletionBackoff(t.CleanupAttempts + 1))
		if err := s.Tasks.RecordCleanupFailure(ctx, t.ID, message, blocked, next); err != nil {
			failures = append(failures, err)
		}
		return errors.Join(failures...)
	}
	if waiting {
		return nil
	}
	switch err := s.Tasks.MarkClosed(ctx, t.ID); {
	case errors.Is(err, projectrepo.ErrInvalidState):
		// A child is still being cleaned up; a later pass closes this one.
		return nil
	case err != nil:
		return err
	}
	s.record(ctx, t.ProjectID, auditActionTaskClosed, auditResourceTask, t.ID)
	return nil
}

func (s *TaskSweeper) delete(ctx context.Context, environmentID string) error {
	ctx, cancel := context.WithTimeout(ctx, environmentDeletionTimeout)
	defer cancel()
	return s.Deleter.DeleteEnvironment(ctx, environmentID)
}

func (s *TaskSweeper) deleteResources(ctx context.Context, hook taskResourceHook, t projectrepo.Task) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, environmentDeletionTimeout)
	defer cancel()
	return hook.OnTaskClosed(ctx, t.ProjectID, t.ID, t.ClusterID)
}

// record audits what the sweeper did; the actor is the Project Service itself.
func (s *TaskSweeper) record(ctx context.Context, projectID, action, resourceType, resourceID string) {
	s.Audit.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    auditlog.ActorServiceAccount,
		ActorID:      auditSystemActorID,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Outcome:      auditlog.OutcomeSuccess,
	})
}

// Run ticks every interval until ctx is cancelled; a failed Tick is logged and
// retried by the next one.
func (s *TaskSweeper) Run(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			logger.Error("project task sweep failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
