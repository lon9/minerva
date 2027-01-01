package admin

import (
	"context"

	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/rbac"
)

// Notification event_types this file's record* helpers publish (2026-09-24
// decision, extending Phase 7's access_request.approved/rejected -
// notification.go). Named service.verb like Project Service's own event_types,
// not the dotted permission_key shape.
const (
	notificationEventTypeAccessRequestCreated     = "access_request.created"
	notificationEventTypeRoleBindingCreated       = "role_binding.created"
	notificationEventTypeRoleBindingDeleted       = "role_binding.deleted"
	notificationEventTypeOperatorGranted          = "operator.granted"
	notificationEventTypeOperatorRevoked          = "operator.revoked"
	notificationEventTypeServiceAccountKeyRotated = "service_account.key_rotated"
	notificationEventTypeServiceAccountDeleted    = "service_account.deleted"
)

// recordAccessRequestCreatedEvent publishes a PROJECT-scoped event so
// whoever holds PermissionIAMNotificationsReceive on projectID (i.e. an
// Owner/Admin-tier role holder, a decider) learns a new request is waiting -
// unlike project.notifications.receive's tier=reader, this key is tier=admin
// (permissions.go), so the audience is narrower than every project viewer.
func (s *PlatformServer) recordAccessRequestCreatedEvent(ctx context.Context, projectID string) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType: notificationEventTypeAccessRequestCreated,
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityInfo,
		ProjectID: projectID,
	})
}

// recordRoleBindingCreatedEvent and recordRoleBindingDeletedEvent publish a
// PRINCIPAL-scoped event to the bound principal - the person or
// ServiceAccount whose access just changed. A GROUP or PROJECT_AGENT principal is skipped (the latter has no recipient): a
// notification's PRINCIPAL scope resolves one recipient directly (design doc
// 4章), and expanding a GROUP into its members' notifications is out of
// scope here (known limitation).
func (s *Server) recordRoleBindingCreatedEvent(ctx context.Context, principal rbac.Principal) {
	if principal.Type == rbac.PrincipalGroup || principal.Type == rbac.PrincipalProjectAgent {
		return
	}
	s.notifications.Record(ctx, platformevents.Event{
		EventType:   notificationEventTypeRoleBindingCreated,
		Scope:       platformevents.ScopePrincipal,
		Severity:    platformevents.SeverityInfo,
		PrincipalID: principal.ID,
	})
}

func (s *Server) recordRoleBindingDeletedEvent(ctx context.Context, principal rbac.Principal) {
	if principal.Type == rbac.PrincipalGroup || principal.Type == rbac.PrincipalProjectAgent {
		return
	}
	s.notifications.Record(ctx, platformevents.Event{
		EventType:   notificationEventTypeRoleBindingDeleted,
		Scope:       platformevents.ScopePrincipal,
		Severity:    platformevents.SeverityWarning,
		PrincipalID: principal.ID,
	})
}

// recordOperatorGrantedEvent and recordOperatorRevokedEvent publish a
// PRINCIPAL-scoped event to the affected User - Operators are user_id-only
// (ADR-0017), so there is no GROUP case to guard against here.
func (s *PlatformServer) recordOperatorGrantedEvent(ctx context.Context, userID string) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType:   notificationEventTypeOperatorGranted,
		Scope:       platformevents.ScopePrincipal,
		Severity:    platformevents.SeverityWarning,
		PrincipalID: userID,
	})
}

func (s *PlatformServer) recordOperatorRevokedEvent(ctx context.Context, userID string) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType:   notificationEventTypeOperatorRevoked,
		Scope:       platformevents.ScopePrincipal,
		Severity:    platformevents.SeverityWarning,
		PrincipalID: userID,
	})
}

// recordServiceAccountKeyRotatedEvent and recordServiceAccountDeletedEvent
// publish a PROJECT-scoped event: repo.ServiceAccount carries no owner/creator
// principal_id (db/repo/service_account_repository.go), so the only natural
// recipient is the account's project, fanned out the same way as
// recordAccessRequestCreatedEvent above.
func (s *Server) recordServiceAccountKeyRotatedEvent(ctx context.Context, projectID string) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType: notificationEventTypeServiceAccountKeyRotated,
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityWarning,
		ProjectID: projectID,
	})
}

func (s *Server) recordServiceAccountDeletedEvent(ctx context.Context, projectID string) {
	s.notifications.Record(ctx, platformevents.Event{
		EventType: notificationEventTypeServiceAccountDeleted,
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityWarning,
		ProjectID: projectID,
	})
}
