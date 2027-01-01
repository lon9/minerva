package notification

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

const validULID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

func validEvent() *notificationv1.NotificationEvent {
	return &notificationv1.NotificationEvent{
		NotificationEventId: validULID,
		EventType:           "project.created",
		Scope:               notificationv1.Scope_SCOPE_GLOBAL,
		Severity:            notificationv1.Severity_SEVERITY_INFO,
		OccurTime:           timestamppb.New(time.Now()),
		Payload:             `{"name":"demo"}`,
	}
}

func TestValidateEventAcceptsAWellFormedGlobalEvent(t *testing.T) {
	if err := validateEvent(validEvent()); err != nil {
		t.Fatalf("validateEvent = %v, want nil", err)
	}
}

func TestValidateEventRejectsBadID(t *testing.T) {
	e := validEvent()
	e.NotificationEventId = "not-a-ulid"
	if err := validateEvent(e); err == nil {
		t.Fatal("validateEvent: want an error for a non-ULID id")
	}
}

func TestValidateEventRejectsMissingEventType(t *testing.T) {
	e := validEvent()
	e.EventType = ""
	if err := validateEvent(e); err == nil {
		t.Fatal("validateEvent: want an error for a missing event_type")
	}
}

func TestValidateEventRejectsUnspecifiedScope(t *testing.T) {
	e := validEvent()
	e.Scope = notificationv1.Scope_SCOPE_UNSPECIFIED
	if err := validateEvent(e); err == nil {
		t.Fatal("validateEvent: want an error for SCOPE_UNSPECIFIED")
	}
}

func TestValidateEventRejectsUnspecifiedSeverity(t *testing.T) {
	e := validEvent()
	e.Severity = notificationv1.Severity_SEVERITY_UNSPECIFIED
	if err := validateEvent(e); err == nil {
		t.Fatal("validateEvent: want an error for SEVERITY_UNSPECIFIED")
	}
}

func TestValidateEventAcceptsEveryKnownSeverity(t *testing.T) {
	for _, s := range []notificationv1.Severity{
		notificationv1.Severity_SEVERITY_INFO,
		notificationv1.Severity_SEVERITY_WARNING,
		notificationv1.Severity_SEVERITY_ERROR,
	} {
		e := validEvent()
		e.Severity = s
		if err := validateEvent(e); err != nil {
			t.Fatalf("validateEvent(severity=%v) = %v, want nil", s, err)
		}
	}
}

func TestValidateEventRejectsMissingOccurredAt(t *testing.T) {
	e := validEvent()
	e.OccurTime = nil
	if err := validateEvent(e); err == nil {
		t.Fatal("validateEvent: want an error for a missing occurred_at")
	}
}

func TestValidateEventRejectsInvalidPayloadJSON(t *testing.T) {
	e := validEvent()
	e.Payload = "{not json"
	if err := validateEvent(e); err == nil {
		t.Fatal("validateEvent: want an error for payload that is not valid JSON")
	}
}

func TestValidateEventAllowsEmptyPayload(t *testing.T) {
	e := validEvent()
	e.Payload = ""
	if err := validateEvent(e); err != nil {
		t.Fatalf("validateEvent with empty payload = %v, want nil", err)
	}
}

func TestValidateEventProjectScopeRequiresProjectID(t *testing.T) {
	e := validEvent()
	e.Scope = notificationv1.Scope_SCOPE_PROJECT
	e.ProjectId = ""
	if err := validateEvent(e); err == nil {
		t.Fatal("validateEvent: want an error when scope=PROJECT has no project_id")
	}
}

func TestValidateEventProjectScopeRequiresAWellFormedProjectID(t *testing.T) {
	e := validEvent()
	e.Scope = notificationv1.Scope_SCOPE_PROJECT
	e.ProjectId = "not-a-uuid"
	if err := validateEvent(e); err == nil {
		t.Fatal("validateEvent: want an error when project_id is not shaped like a Project ID")
	}
}

func TestValidateEventProjectScopeAcceptsAWellFormedProjectID(t *testing.T) {
	e := validEvent()
	e.Scope = notificationv1.Scope_SCOPE_PROJECT
	e.ProjectId = "00000000-0000-0000-0000-000000000001"
	if err := validateEvent(e); err != nil {
		t.Fatalf("validateEvent = %v, want nil", err)
	}
}

func TestValidateEventPrincipalScopeRequiresPrincipalID(t *testing.T) {
	e := validEvent()
	e.Scope = notificationv1.Scope_SCOPE_PRINCIPAL
	e.PrincipalId = ""
	if err := validateEvent(e); err == nil {
		t.Fatal("validateEvent: want an error when scope=PRINCIPAL has no principal_id")
	}
}

func TestValidateEventPrincipalScopeAcceptsAPrincipalID(t *testing.T) {
	e := validEvent()
	e.Scope = notificationv1.Scope_SCOPE_PRINCIPAL
	e.PrincipalId = "u_123"
	if err := validateEvent(e); err != nil {
		t.Fatalf("validateEvent = %v, want nil", err)
	}
}

func TestValidateEventOperatorScopeNeedsNeitherProjectNorPrincipalID(t *testing.T) {
	e := validEvent()
	e.Scope = notificationv1.Scope_SCOPE_OPERATOR
	if err := validateEvent(e); err != nil {
		t.Fatalf("validateEvent = %v, want nil", err)
	}
}

func TestValidateEventRejectsOverlongEventType(t *testing.T) {
	e := validEvent()
	e.EventType = strings.Repeat("x", maxEventTypeLength+1)
	if err := validateEvent(e); err == nil {
		t.Fatal("validateEvent: want an error for an overlong event_type")
	}
}

func TestValidateEventRejectsOversizedPayload(t *testing.T) {
	e := validEvent()
	e.Payload = `{"x":"` + strings.Repeat("a", maxPayloadBytes) + `"}`
	if err := validateEvent(e); err == nil {
		t.Fatal("validateEvent: want an error for an oversized payload")
	}
}
