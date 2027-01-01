package project

import (
	"context"
	"fmt"
)

// notificationServiceName is the service_name Notification Service's
// trusted ServiceAccount registers under (IAM's trusted_system_services,
// ADR-0025/ADR-0029) - mirrors Audit Log Service's "audit" (docs/guides/RUNBOOK.md),
// short and stable regardless of the binary's own name
// (cmd/notification-worker).
const notificationServiceName = "notification"

// NotificationServiceEnabler implements CoreServiceEnabler (project_service.go)
// by resolving Notification Service's registered operator_endpoint and
// calling its ServiceOperatorService.OnProjectServiceEnabled - the same
// TrustedServiceEndpointResolver/ServiceOperatorNotifier collaborators
// ServiceEnablementService.EnableService uses for an opt-in service, reused
// here for CreateProject's own unconditional call.
type NotificationServiceEnabler struct {
	endpoints TrustedServiceEndpointResolver
	notifier  ServiceOperatorNotifier
}

// NewNotificationServiceEnabler wires a NotificationServiceEnabler.
func NewNotificationServiceEnabler(endpoints TrustedServiceEndpointResolver, notifier ServiceOperatorNotifier) *NotificationServiceEnabler {
	return &NotificationServiceEnabler{endpoints: endpoints, notifier: notifier}
}

// NotifyProjectCreated implements CoreServiceEnabler.
func (e *NotificationServiceEnabler) NotifyProjectCreated(ctx context.Context, projectID string) error {
	endpoint, err := e.endpoints.ResolveEndpoint(ctx, notificationServiceName)
	if err != nil {
		return fmt.Errorf("project: resolve endpoint for service %q: %w", notificationServiceName, err)
	}
	if err := e.notifier.NotifyProjectServiceEnabled(ctx, endpoint, projectID); err != nil {
		return fmt.Errorf("project: notify service %q enabled for project %s: %w", notificationServiceName, projectID, err)
	}
	return nil
}
