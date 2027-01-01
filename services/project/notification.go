package project

import (
	"context"
	"encoding/json"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/platformevents"
)

// Notification event_types Project Service publishes
// (docs/todo/notification-service-implementation-todo.md Phase 7,
// notification-service-design.md 3.1節). Named service.verb ("project" is
// implied by source_service), unlike the dotted service.resource.action shape
// of a permission_key - event_type is a display-only free string
// notification-worker never validates (design doc 3.3節).
const (
	notificationEventTypeProjectCreated = "project.created"
	// Deletion lifecycle events (ADR-0074 addendum c): fired at each state
	// transition, while recipients can still be resolved from the Project's
	// RoleBindings. The final project.deleted is deliberately not a
	// notification (audit event only).
	notificationEventTypeProjectDeleteRequested = "project.delete_requested"
	notificationEventTypeProjectUndeleted       = "project.undeleted"
	// A Task about to expire (ADR-0157), sent only to its creator.
	notificationEventTypeTaskExpiring = "task.expiring"
)

// WithNotificationRecorder makes the Server publish Project create/delete
// events to Notification Service (notification-service-design.md 3章). Without
// it, or with a nil recorder, nothing is published. Recording never changes an
// RPC's result: platformevents.Recorder.Record neither blocks nor fails.
func WithNotificationRecorder(r platformevents.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.notifications = r
		}
	}
}

// maxNotificationNameBytes bounds the project name copied into a
// project.created event's payload, mirroring maxAuditNameBytes: an unbounded
// name could push the event over platformevents' maxEventBytes, which the
// client drops rather than resends - the create event would then never reach
// notification-worker.
const maxNotificationNameBytes = 256

// projectCreatedPayload is the event-specific payload of a project.created
// event. The name is caller-controlled, so it is bounded and JSON-encoded
// rather than concatenated (mirrors projectCreateMetadata).
func projectCreatedPayload(name string) string {
	b, err := json.Marshal(struct {
		Name string `json:"name"`
	}{Name: truncateUTF8(name, maxNotificationNameBytes)})
	if err != nil {
		return ""
	}
	return string(b)
}

// taskExpiringPayload names the Task and when what it owns is deleted. A
// PRINCIPAL event carries no project_id of its own, so the payload does.
func taskExpiringPayload(t projectrepo.Task) string {
	b, err := json.Marshal(struct {
		ProjectID   string `json:"project_id"`
		TaskID      string `json:"task_id"`
		Description string `json:"description"`
		ExpireTime  string `json:"expire_time"`
	}{t.ProjectID, t.ID, truncateUTF8(t.Description, maxNotificationNameBytes), t.ExpireTime.UTC().Format(time.RFC3339)})
	if err != nil {
		return ""
	}
	return string(b)
}

// recordProjectCreatedEvent publishes a PROJECT-scoped project.created event
// for projectID, so whoever holds project.notifications.receive on it is
// notified (4章's fan-out). By the time CreateProject returns successfully,
// Service.CreateProject has already granted the creator Owner (ADR-0020), so
// that RoleBinding exists for the fan-out to resolve against.
func (s *Server) recordProjectCreatedEvent(ctx context.Context, projectID, name string) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType: notificationEventTypeProjectCreated,
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityInfo,
		ProjectID: projectID,
		Payload:   projectCreatedPayload(name),
	})
}

// recordProjectDeleteRequestedEvent publishes a PROJECT-scoped
// project.delete_requested event for projectID. Unlike audit's
// recordDeleteAttempt, this is only ever called after DeleteProject has
// actually succeeded (connect_project.go), so projectID is already known to
// have named a real Project - no shape check is needed here, and a denied or
// failed request publishes nothing (there is nothing worth notifying anyone
// about).
func (s *Server) recordProjectDeleteRequestedEvent(ctx context.Context, projectID string) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType: notificationEventTypeProjectDeleteRequested,
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityWarning,
		ProjectID: projectID,
	})
}

// recordProjectUndeletedEvent publishes project.undeleted after a successful
// UndeleteProject.
func (s *Server) recordProjectUndeletedEvent(ctx context.Context, projectID string) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType: notificationEventTypeProjectUndeleted,
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityInfo,
		ProjectID: projectID,
	})
}
