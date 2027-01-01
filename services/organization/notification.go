package organization

import (
	"context"
	"encoding/json"

	"github.com/lon9/minerva/pkg/platformevents"
)

// Notification event_types this Server publishes
// (docs/todo/organization-service-implementation-todo.md Phase 4). Named
// service.verb, mirroring services/project/notification.go's identical
// shape.
const (
	notificationEventTypeOrganizationCreated = "organization.created"
	notificationEventTypeMemberAdded         = "organization.member_added"
	notificationEventTypeMemberRemoved       = "organization.member_removed"
)

// WithNotificationRecorder makes the Server publish Organization create and
// membership-change events to Notification Service. Without it, or with a
// nil recorder, nothing is published. Recording never changes an RPC's
// result: platformevents.Recorder.Record neither blocks nor fails.
func WithNotificationRecorder(r platformevents.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.notifications = r
		}
	}
}

// maxNotificationNameBytes bounds the Organization name copied into an
// organization.created event's payload, mirroring maxAuditFieldBytes: an
// unbounded name could push the event over platformevents' per-event size
// limit, which the client drops rather than resends.
const maxNotificationNameBytes = 256

// organizationCreatedPayload is the event-specific payload of an
// organization.created event. The name is caller-controlled, so it is
// bounded and JSON-encoded rather than concatenated (mirrors
// organizationCreateMetadata).
func organizationCreatedPayload(name string) string {
	b, err := json.Marshal(struct {
		Name string `json:"name"`
	}{Name: truncateUTF8(name, maxNotificationNameBytes)})
	if err != nil {
		return ""
	}
	return string(b)
}

// recordOrganizationCreatedEvent publishes a PRINCIPAL-scoped
// organization.created event to createdBy: CreateOrganization has already
// added them to organization_members as owner by the time this runs
// (organization_service.go), so they are the one principal guaranteed to
// already see the new Organization.
func (s *Server) recordOrganizationCreatedEvent(ctx context.Context, createdBy, name string) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType:   notificationEventTypeOrganizationCreated,
		Scope:       platformevents.ScopePrincipal,
		Severity:    platformevents.SeverityInfo,
		PrincipalID: createdBy,
		Payload:     organizationCreatedPayload(name),
	})
}

// recordMemberAddedEvent and recordMemberRemovedEvent publish a
// PRINCIPAL-scoped event to the affected principal, mirroring
// services/iam/admin's recordRoleBindingCreatedEvent/Deleted: a member add
// or remove is, from the affected principal's point of view, a grant or
// revocation of access to the Organization.
func (s *Server) recordMemberAddedEvent(ctx context.Context, principalID string) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType:   notificationEventTypeMemberAdded,
		Scope:       platformevents.ScopePrincipal,
		Severity:    platformevents.SeverityInfo,
		PrincipalID: principalID,
	})
}

func (s *Server) recordMemberRemovedEvent(ctx context.Context, principalID string) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType:   notificationEventTypeMemberRemoved,
		Scope:       platformevents.ScopePrincipal,
		Severity:    platformevents.SeverityWarning,
		PrincipalID: principalID,
	})
}
