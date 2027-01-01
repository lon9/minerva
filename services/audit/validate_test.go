package audit

import (
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

var validationNow = time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)

const validULID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

// validEvent is an event that passes validation at validationNow.
func validEvent() *auditv1.AuditEvent {
	return &auditv1.AuditEvent{
		AuditEventId:  validULID,
		ProjectId:     "proj-1",
		OccurTime:     timestamppb.New(validationNow.Add(-time.Second)),
		ActorType:     auditv1.ActorType_ACTOR_TYPE_USER,
		ActorId:       "user-1",
		Action:        "iam.rolebindings.create",
		ResourceType:  "role_binding",
		ResourceId:    "rb-1",
		Outcome:       auditv1.Outcome_OUTCOME_SUCCESS,
		SourceService: "iam-admin",
		Metadata:      `{"role":"admin"}`,
	}
}

func TestValidateEventAcceptsAValidEvent(t *testing.T) {
	// Arrange
	e := validEvent()

	// Act
	err := validateEvent(e, validationNow)

	// Assert
	if err != nil {
		t.Fatalf("validateEvent() = %v, want nil", err)
	}
}

func TestValidateEventAllowsEmptyOptionalFields(t *testing.T) {
	// Arrange
	e := validEvent()
	e.ResourceId, e.TraceId, e.RequestId, e.Metadata = "", "", "", ""

	// Act
	err := validateEvent(e, validationNow)

	// Assert
	if err != nil {
		t.Fatalf("validateEvent() = %v, want nil (resource_id, trace_id, request_id, metadata are optional)", err)
	}
}

func TestValidateEventRejectsStructuralProblems(t *testing.T) {
	tests := []struct {
		name       string
		mutate     func(e *auditv1.AuditEvent)
		wantReason string
	}{
		{"missing id", func(e *auditv1.AuditEvent) { e.AuditEventId = "" }, reasonInvalidID},
		{"short id", func(e *auditv1.AuditEvent) { e.AuditEventId = validULID[:25] }, reasonInvalidID},
		{"long id", func(e *auditv1.AuditEvent) { e.AuditEventId = validULID + "0" }, reasonInvalidID},
		{"lowercase ulid", func(e *auditv1.AuditEvent) { e.AuditEventId = strings.ToLower(validULID) }, reasonInvalidID},
		{"ulid with excluded letter U", func(e *auditv1.AuditEvent) { e.AuditEventId = "01ARZ3NDEKTSV4RRFFQ69G5FAU" }, reasonInvalidID},
		{"ulid overflowing 128 bits", func(e *auditv1.AuditEvent) { e.AuditEventId = "81ARZ3NDEKTSV4RRFFQ69G5FAV" }, reasonInvalidID},
		{"missing project_id", func(e *auditv1.AuditEvent) { e.ProjectId = "" }, reasonMissingField},
		{"missing actor_id", func(e *auditv1.AuditEvent) { e.ActorId = "" }, reasonMissingField},
		{"missing action", func(e *auditv1.AuditEvent) { e.Action = "" }, reasonMissingField},
		{"missing resource_type", func(e *auditv1.AuditEvent) { e.ResourceType = "" }, reasonMissingField},
		{"missing source_service", func(e *auditv1.AuditEvent) { e.SourceService = "" }, reasonMissingField},
		{"missing occurred_at", func(e *auditv1.AuditEvent) { e.OccurTime = nil }, reasonMissingField},
		{"unspecified actor_type", func(e *auditv1.AuditEvent) { e.ActorType = auditv1.ActorType_ACTOR_TYPE_UNSPECIFIED }, reasonInvalidEnum},
		{"unknown actor_type", func(e *auditv1.AuditEvent) { e.ActorType = auditv1.ActorType(99) }, reasonInvalidEnum},
		{"unspecified outcome", func(e *auditv1.AuditEvent) { e.Outcome = auditv1.Outcome_OUTCOME_UNSPECIFIED }, reasonInvalidEnum},
		{"unknown outcome", func(e *auditv1.AuditEvent) { e.Outcome = auditv1.Outcome(99) }, reasonInvalidEnum},
		{"metadata is not JSON", func(e *auditv1.AuditEvent) { e.Metadata = "{not json" }, reasonInvalidMetadata},
		{"occurred_at out of timestamp range", func(e *auditv1.AuditEvent) {
			e.OccurTime = &timestamppb.Timestamp{Seconds: -62135596801}
		}, reasonOccurredAtWindow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			e := validEvent()
			tt.mutate(e)

			// Act
			err := validateEvent(e, validationNow)

			// Assert
			var rej *rejection
			if !errors.As(err, &rej) {
				t.Fatalf("validateEvent() = %v, want a *rejection", err)
			}
			if rej.Reason != tt.wantReason {
				t.Errorf("reason = %q, want %q (detail %q)", rej.Reason, tt.wantReason, rej.Detail)
			}
		})
	}
}

// The window keeps an accepted event out of an already-expired partition
// (audit-log-design.md 4.1節): recorded_at - occurred_at <= 7d and
// occurred_at - recorded_at <= 5min.
func TestValidateEventOccurredAtWindow(t *testing.T) {
	tests := []struct {
		name       string
		occurredAt time.Time
		wantReject bool
	}{
		{"exactly 7 days in the past", validationNow.Add(-7 * 24 * time.Hour), false},
		{"1ms beyond 7 days in the past", validationNow.Add(-7*24*time.Hour - time.Millisecond), true},
		{"months in the past", validationNow.AddDate(0, -3, 0), true},
		{"exactly 5 minutes in the future", validationNow.Add(5 * time.Minute), false},
		{"1ms beyond 5 minutes in the future", validationNow.Add(5*time.Minute + time.Millisecond), true},
		{"a day in the future", validationNow.Add(24 * time.Hour), true},
		{"now", validationNow, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			e := validEvent()
			e.OccurTime = timestamppb.New(tt.occurredAt)

			// Act
			err := validateEvent(e, validationNow)

			// Assert
			var rej *rejection
			gotReject := errors.As(err, &rej)
			if gotReject != tt.wantReject {
				t.Fatalf("validateEvent() = %v, want rejected=%v", err, tt.wantReject)
			}
			if gotReject && rej.Reason != reasonOccurredAtWindow {
				t.Errorf("reason = %q, want %q", rej.Reason, reasonOccurredAtWindow)
			}
		})
	}
}

func TestValidateEventIgnoresClientRecordedAt(t *testing.T) {
	// Arrange: recorded_at is the writer's to assign; a wild client value must not matter.
	e := validEvent()
	e.RecordTime = timestamppb.New(validationNow.AddDate(-5, 0, 0))

	// Act
	err := validateEvent(e, validationNow)

	// Assert
	if err != nil {
		t.Fatalf("validateEvent() = %v, want nil (recorded_at is ignored)", err)
	}
}

// Field caps bound what an unauthenticated sender can push into ClickHouse's
// LowCardinality columns and the writer's memory (review finding M2).
func TestValidateEventEnforcesFieldLimits(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	tests := []struct {
		name       string
		mutate     func(e *auditv1.AuditEvent)
		wantReject bool
		wantReason string
	}{
		{"project_id at the limit", func(e *auditv1.AuditEvent) { e.ProjectId = long(maxIDLength) }, false, ""},
		{"project_id over the limit", func(e *auditv1.AuditEvent) { e.ProjectId = long(maxIDLength + 1) }, true, reasonInvalidField},
		{"actor_id over the limit", func(e *auditv1.AuditEvent) { e.ActorId = long(maxIDLength + 1) }, true, reasonInvalidField},
		{"resource_id over the limit", func(e *auditv1.AuditEvent) { e.ResourceId = long(maxIDLength + 1) }, true, reasonInvalidField},
		{"action over the limit", func(e *auditv1.AuditEvent) { e.Action = long(maxNameLength + 1) }, true, reasonInvalidField},
		{"resource_type over the limit", func(e *auditv1.AuditEvent) { e.ResourceType = long(maxNameLength + 1) }, true, reasonInvalidField},
		{"trace_id over the limit", func(e *auditv1.AuditEvent) { e.TraceId = long(maxIDLength + 1) }, true, reasonInvalidField},
		{"request_id over the limit", func(e *auditv1.AuditEvent) { e.RequestId = long(maxIDLength + 1) }, true, reasonInvalidField},
		{"metadata at the limit", func(e *auditv1.AuditEvent) { e.Metadata = `"` + long(maxMetadataBytes-2) + `"` }, false, ""},
		{"metadata over the limit", func(e *auditv1.AuditEvent) { e.Metadata = `"` + long(maxMetadataBytes) + `"` }, true, reasonInvalidMetadata},
		{"source_service with uppercase and spaces", func(e *auditv1.AuditEvent) { e.SourceService = "Evil Service" }, true, reasonInvalidField},
		{"source_service too long", func(e *auditv1.AuditEvent) { e.SourceService = long(64) }, true, reasonInvalidField},
		{"source_service like a service name", func(e *auditv1.AuditEvent) { e.SourceService = "project-admin" }, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			e := validEvent()
			tt.mutate(e)

			// Act
			err := validateEvent(e, validationNow)

			// Assert
			var rej *rejection
			gotReject := errors.As(err, &rej)
			if gotReject != tt.wantReject {
				t.Fatalf("validateEvent() = %v, want rejected=%v", err, tt.wantReject)
			}
			if gotReject && rej.Reason != tt.wantReason {
				t.Errorf("reason = %q, want %q", rej.Reason, tt.wantReason)
			}
		})
	}
}
