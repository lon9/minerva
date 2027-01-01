package admin

import (
	"context"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/platformevents"
)

// Notification event_types IAM Admin publishes
// (docs/todo/notification-service-implementation-todo.md Phase 7,
// notification-service-design.md 3.1節). PRINCIPAL-scoped: design doc 4章's
// table says PRINCIPAL needs no fan-out, so unlike Project Service's
// project.notifications.receive (services/project/permissions.go), IAM Admin
// registers no notification-only permission_key for these - the requester is
// always exactly who decides to see the decision.
const (
	notificationEventTypeAccessRequestApproved = "access_request.approved"
	notificationEventTypeAccessRequestRejected = "access_request.rejected"
)

// WithNotificationRecorder makes the Server publish AccessRequest decision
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

// recordAccessRequestDecisionEvent publishes a PRINCIPAL-scoped event to ar's
// requester - never the decider - so the person (or ServiceAccount) who asked
// for access learns the outcome. Unlike Project Service's create/delete
// events, this carries no project_id: PRINCIPAL scope resolves the recipient
// directly from principal_id (design doc 4章), with no fan-out to filter by
// project, so there is nothing for one to gate.
func (s *Server) recordAccessRequestDecisionEvent(ctx context.Context, eventType string, severity platformevents.Severity, ar repo.ProjectAccessRequest) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType:   eventType,
		Scope:       platformevents.ScopePrincipal,
		Severity:    severity,
		PrincipalID: ar.RequesterPrincipalID,
	})
}
