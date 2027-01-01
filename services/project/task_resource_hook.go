package project

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// The services whose resources can be created with a task_id (ADR-0157), in
// the order they are told. Routing goes before the Task's Environments are
// deleted, because removing a domain's route needs its Namespace; the others
// go after, when no workload of the Task uses them.
var (
	TaskServicesBeforeEnvironments = []string{"routing"}
	TaskServicesAfterEnvironments  = []string{"pubsub", "storage", "secret", "application"}
)

// TaskClosedNotifier calls a service's idempotent
// ServiceOperatorService.OnTaskClosed at endpoint.
type TaskClosedNotifier interface {
	NotifyTaskClosed(ctx context.Context, endpoint, projectID, taskID, clusterID string) (done bool, err error)
}

// TaskResourceHook deletes what a closing Task owns in services, the same shape
// as EnvironmentDeletionHook. A service the Project has not enabled holds
// nothing of it and is skipped.
type TaskResourceHook struct {
	services    []string
	enablements usedServiceLister
	endpoints   TrustedServiceEndpointResolver
	notifier    TaskClosedNotifier
}

func NewTaskResourceHook(services []string, enablements usedServiceLister, endpoints TrustedServiceEndpointResolver, notifier TaskClosedNotifier) *TaskResourceHook {
	return &TaskResourceHook{services: services, enablements: enablements, endpoints: endpoints, notifier: notifier}
}

// OnTaskClosed tells every service the Project ever enabled, also after one failed, so that one
// refusal does not keep the others' resources alive. done is true once all of
// them have nothing left.
func (h *TaskResourceHook) OnTaskClosed(ctx context.Context, projectID, taskID, clusterID string) (bool, error) {
	used, err := h.enablements.ListEverEnabled(ctx, projectID)
	if err != nil {
		return false, fmt.Errorf("project: list used services for project %s: %w", projectID, err)
	}
	done := true
	var refused, failed []error
	for _, service := range h.services {
		if !slices.Contains(used, service) {
			continue
		}
		serviceDone, err := h.notify(ctx, service, projectID, taskID, clusterID)
		var refusal *DeletionRefusedError
		switch {
		case errors.As(err, &refusal):
			refused = append(refused, err)
		case err != nil:
			failed = append(failed, fmt.Errorf("project: notify %s of closed task %s: %w", service, taskID, err))
		}
		done = done && serviceDone
	}
	// A refusal comes first: it is what the user can act on.
	if len(refused) > 0 {
		return false, refused[0]
	}
	return done && len(failed) == 0, errors.Join(failed...)
}

func (h *TaskResourceHook) notify(ctx context.Context, service, projectID, taskID, clusterID string) (bool, error) {
	endpoint, err := h.endpoints.ResolveEndpoint(ctx, service)
	if err != nil {
		return false, err
	}
	return h.notifier.NotifyTaskClosed(ctx, endpoint, projectID, taskID, clusterID)
}
