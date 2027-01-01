// Package audit implements the Audit Log Service's ingest path: validation,
// retention-class resolution, group commit into ClickHouse, and the
// AuditIngestService gRPC handler (audit-log-design.md 4章・6章, ADR-0048).
package audit

import (
	"encoding/json"
	"time"

	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/ingestreject"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

const (
	// PastWindow and FutureWindow bound how far occurred_at may sit from the
	// writer's clock (audit-log-design.md 4.1節). occurred_at is part of the
	// partition key, so an unbounded past value could land an event in an
	// already-expired partition, where the next prune would erase it. 7 days is
	// well inside the shortest retention class (30d) plus its month-end grace,
	// yet long enough to absorb a sender's queue backlog during an outage.
	PastWindow   = 7 * 24 * time.Hour
	FutureWindow = 5 * time.Minute
)

// Rejection reasons. They label the rejection metric and the log line, so they
// are a closed set: never put user input in one.
const (
	reasonInvalidID        = "invalid_id"
	reasonMissingField     = "missing_field"
	reasonInvalidEnum      = "invalid_enum"
	reasonInvalidMetadata  = "invalid_metadata"
	reasonInvalidField     = "invalid_field"
	reasonOccurredAtWindow = "occurred_at_window"
)

// Field caps. The senders are authenticated trusted services, but a bug in one
// (or a compromised one) must not be able to bloat the store: several columns
// are LowCardinality, so an unbounded value could bloat their dictionaries and
// the writer's memory.
const (
	maxIDLength      = 256       // project_id, actor_id, resource_id, trace_id, request_id
	maxNameLength    = 128       // action, resource_type
	maxMetadataBytes = 16 * 1024 // metadata JSON
)

// rejection is a validation failure of one event. It is reported per event as
// EVENT_STATUS_REJECTED_VALIDATION; resending the same event cannot succeed.
type rejection = ingestreject.Rejection

func reject(reason, format string, args ...any) *rejection {
	return ingestreject.New(reason, format, args...)
}

// validateEvent checks e against the ingest contract: required fields, enum
// values, the id format and the occurred_at window relative to now. It returns
// a *rejection, or nil. recorded_at is never read: the writer does not trust a
// client value for it (the ClickHouse column default assigns it).
//
// Matching source_service against the authenticated peer is
// NewIngestAuthInterceptor's job (ADR-0050), not this function's: this only
// checks that the value is shaped like a service name.
func validateEvent(e *auditv1.AuditEvent, now time.Time) error {
	if !idfmt.IsULID(e.GetAuditEventId()) {
		return reject(reasonInvalidID, "id must be a 26-character ULID")
	}
	for _, f := range []struct{ name, value string }{
		{"project_id", e.GetProjectId()},
		{"actor_id", e.GetActorId()},
		{"action", e.GetAction()},
		{"resource_type", e.GetResourceType()},
		{"source_service", e.GetSourceService()},
	} {
		if f.value == "" {
			return reject(reasonMissingField, "%s is required", f.name)
		}
	}
	if e.GetOccurTime() == nil {
		return reject(reasonMissingField, "occurred_at is required")
	}
	if !knownActorType(e.GetActorType()) {
		return reject(reasonInvalidEnum, "actor_type %d is not a valid actor type", e.GetActorType())
	}
	if !knownOutcome(e.GetOutcome()) {
		return reject(reasonInvalidEnum, "outcome %d is not a valid outcome", e.GetOutcome())
	}
	if err := checkFieldLimits(e); err != nil {
		return err
	}
	if err := checkOccurredAt(e, now); err != nil {
		return err
	}
	if m := e.GetMetadata(); m != "" && !json.Valid([]byte(m)) {
		return reject(reasonInvalidMetadata, "metadata must be a JSON document")
	}
	return nil
}

// checkFieldLimits bounds every free-text field and requires source_service to
// look like a service name, since it is stored as sent.
func checkFieldLimits(e *auditv1.AuditEvent) error {
	for _, f := range []struct {
		name  string
		value string
		max   int
	}{
		{"project_id", e.GetProjectId(), maxIDLength},
		{"actor_id", e.GetActorId(), maxIDLength},
		{"resource_id", e.GetResourceId(), maxIDLength},
		{"trace_id", e.GetTraceId(), maxIDLength},
		{"request_id", e.GetRequestId(), maxIDLength},
		{"action", e.GetAction(), maxNameLength},
		{"resource_type", e.GetResourceType(), maxNameLength},
	} {
		if len(f.value) > f.max {
			return reject(reasonInvalidField, "%s is longer than %d bytes", f.name, f.max)
		}
	}
	if !sourceNamePattern.MatchString(e.GetSourceService()) {
		return reject(reasonInvalidField, "source_service must be a lowercase service name")
	}
	if len(e.GetMetadata()) > maxMetadataBytes {
		return reject(reasonInvalidMetadata, "metadata is longer than %d bytes", maxMetadataBytes)
	}
	return nil
}

func checkOccurredAt(e *auditv1.AuditEvent, now time.Time) error {
	ts := e.GetOccurTime()
	if err := ts.CheckValid(); err != nil {
		return reject(reasonOccurredAtWindow, "occurred_at is not a valid timestamp")
	}
	occurredAt := ts.AsTime()
	if age := now.Sub(occurredAt); age > PastWindow {
		return reject(reasonOccurredAtWindow, "occurred_at is %s in the past, the limit is %s", age.Round(time.Second), PastWindow)
	}
	if ahead := occurredAt.Sub(now); ahead > FutureWindow {
		return reject(reasonOccurredAtWindow, "occurred_at is %s in the future, the limit is %s", ahead.Round(time.Second), FutureWindow)
	}
	return nil
}

func knownActorType(t auditv1.ActorType) bool {
	switch t {
	case auditv1.ActorType_ACTOR_TYPE_USER,
		auditv1.ActorType_ACTOR_TYPE_SERVICE_ACCOUNT,
		auditv1.ActorType_ACTOR_TYPE_OPERATOR:
		return true
	}
	return false
}

func knownOutcome(o auditv1.Outcome) bool {
	switch o {
	case auditv1.Outcome_OUTCOME_SUCCESS,
		auditv1.Outcome_OUTCOME_DENIED,
		auditv1.Outcome_OUTCOME_ERROR:
		return true
	}
	return false
}
