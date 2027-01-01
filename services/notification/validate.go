// Package notification implements Notification Service's ingest path
// (notification-service-design.md 3章, ADR-0053): validation and the
// NotificationIngestService gRPC handler. Every call is authenticated first
// (auth.go, ADR-0050's scheme reused) and the handler stores accepted events
// through db/notificationrepo.
package notification

import (
	"encoding/json"
	"regexp"

	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/ingestreject"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// Rejection reasons. They label the rejection metric and the log line, so
// they are a closed set: never put user input in one.
const (
	reasonInvalidID    = "invalid_id"
	reasonMissingField = "missing_field"
	reasonInvalidEnum  = "invalid_enum"
	reasonInvalidField = "invalid_field"
)

// Field caps. The senders are authenticated trusted services, but a bug in
// one (or a compromised one) must not be able to bloat notification_events
// without bound.
const (
	maxEventTypeLength = 128
	maxPayloadBytes    = 16 * 1024 // mirrors services/audit's metadata cap
)

// rejection is a validation failure of one event. It is reported per event as
// EVENT_STATUS_REJECTED_VALIDATION; resending the same event cannot succeed.
type rejection = ingestreject.Rejection

func reject(reason, format string, args ...any) *rejection {
	return ingestreject.New(reason, format, args...)
}

// projectIDPattern is the shape of projects.id (a Postgres UUID).
var projectIDPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// validateEvent checks e against the ingest contract (design doc 3.3節):
// required fields, the id format, a known scope, and the field required by
// that scope (project_id for PROJECT, principal_id for PRINCIPAL). It never
// checks whether event_type is the "right" one for the scope, or any other
// semantic question about what the sender chose to publish: that is the
// sender's responsibility, not notification-worker's (design doc 3.3節,
// mirroring audit-writer's validation scope). It returns a *rejection, or
// nil.
//
// Matching source_service against the authenticated peer is
// NewIngestAuthInterceptor's job, not this function's: PublishEventsRequest's
// NotificationEvent carries no source_service field at all (it is determined
// from the authenticated connection).
func validateEvent(e *notificationv1.NotificationEvent) error {
	if !idfmt.IsULID(e.GetNotificationEventId()) {
		return reject(reasonInvalidID, "id must be a 26-character ULID")
	}
	if e.GetEventType() == "" {
		return reject(reasonMissingField, "event_type is required")
	}
	if len(e.GetEventType()) > maxEventTypeLength {
		return reject(reasonInvalidField, "event_type is longer than %d bytes", maxEventTypeLength)
	}
	if !knownScope(e.GetScope()) {
		return reject(reasonInvalidEnum, "scope %d is not a valid scope", e.GetScope())
	}
	if !knownSeverity(e.GetSeverity()) {
		return reject(reasonInvalidEnum, "severity %d is not a valid severity", e.GetSeverity())
	}
	if e.GetOccurTime() == nil {
		return reject(reasonMissingField, "occurred_at is required")
	}
	if err := e.GetOccurTime().CheckValid(); err != nil {
		return reject(reasonInvalidField, "occurred_at is not a valid timestamp")
	}
	if err := checkScopeFields(e); err != nil {
		return err
	}
	if p := e.GetPayload(); p != "" {
		if len(p) > maxPayloadBytes {
			return reject(reasonInvalidField, "payload is longer than %d bytes", maxPayloadBytes)
		}
		if !json.Valid([]byte(p)) {
			return reject(reasonInvalidField, "payload must be a JSON document")
		}
	}
	return nil
}

// checkScopeFields requires project_id for ScopeProject (well-formed, like a
// Project ID) and principal_id for ScopePrincipal. PRINCIPAL and OPERATOR
// scopes need neither.
func checkScopeFields(e *notificationv1.NotificationEvent) error {
	switch e.GetScope() {
	case notificationv1.Scope_SCOPE_PROJECT:
		if e.GetProjectId() == "" {
			return reject(reasonMissingField, "project_id is required for scope=PROJECT")
		}
		if !projectIDPattern.MatchString(e.GetProjectId()) {
			return reject(reasonInvalidField, "project_id must be a Project ID")
		}
	case notificationv1.Scope_SCOPE_PRINCIPAL:
		if e.GetPrincipalId() == "" {
			return reject(reasonMissingField, "principal_id is required for scope=PRINCIPAL")
		}
	}
	return nil
}

func knownScope(s notificationv1.Scope) bool {
	switch s {
	case notificationv1.Scope_SCOPE_PRINCIPAL,
		notificationv1.Scope_SCOPE_PROJECT,
		notificationv1.Scope_SCOPE_GLOBAL,
		notificationv1.Scope_SCOPE_OPERATOR:
		return true
	}
	return false
}

func knownSeverity(s notificationv1.Severity) bool {
	switch s {
	case notificationv1.Severity_SEVERITY_INFO,
		notificationv1.Severity_SEVERITY_WARNING,
		notificationv1.Severity_SEVERITY_ERROR:
		return true
	}
	return false
}
