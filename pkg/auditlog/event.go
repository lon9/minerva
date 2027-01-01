package auditlog

import (
	"regexp"
	"strings"
	"time"
)

// Outcome is the result of the audited operation. It mirrors the proto enum
// paas.audit.v1.Outcome so that callers never import the generated types.
type Outcome string

const (
	OutcomeSuccess Outcome = "success"
	OutcomeDenied  Outcome = "denied"
	OutcomeError   Outcome = "error"
)

// ActorType is who performed the operation (paas.audit.v1.ActorType).
type ActorType string

const (
	ActorUser           ActorType = "user"
	ActorServiceAccount ActorType = "service_account"
	ActorOperator       ActorType = "operator"
)

// Event is one audit record as a sending service describes it
// (audit-log-design.md 4.1節). Only ProjectID, ActorType, ActorID, Action and
// Outcome are required from the caller; the writer rejects an event that is
// missing a required field (the rejection is counted, logged and not resent).
type Event struct {
	// ID is a ULID. Left empty, the client generates one when the event is
	// recorded. A caller that retries the same operation must reuse the ID so the
	// writer's deduplication can recognise the repeat.
	ID string
	// ProjectID is the scope; platform-scope events use the internal Project's
	// fixed ID.
	ProjectID string
	// OccurredAt is when the operation happened. Left zero, it is the time of the
	// Record call.
	OccurredAt   time.Time
	ActorType    ActorType
	ActorID      string
	Action       string
	ResourceType string
	ResourceID   string
	Outcome      Outcome
	// TraceID and RequestID correlate the record with a trace and a request.
	// TraceID defaults to the trace in the context given to Record.
	TraceID   string
	RequestID string
	// Metadata is action-specific JSON text.
	Metadata string
}

// eventOverhead is the fixed cost added to an event's string lengths when
// estimating its encoded size: the timestamp, the enums, and field tags.
const eventOverhead = 128

// approxSize estimates the event's size on the wire. It is used only to keep a
// batch under the gRPC message limit, so it errs on the small side of exact.
func (e Event) approxSize() int {
	return eventOverhead + len(e.ID) + len(e.ProjectID) + len(e.ActorType) + len(e.ActorID) +
		len(e.Action) + len(e.ResourceType) + len(e.ResourceID) + len(e.Outcome) +
		len(e.TraceID) + len(e.RequestID) + len(e.Metadata)
}

// sanitized returns e with every invalid UTF-8 byte in its string fields
// replaced by U+FFFD. Protobuf refuses to marshal a string with a bad byte, so
// one such byte (say, in a resource name a caller controls) would otherwise make
// every request holding the event fail, and stop all delivery behind it.
func (e Event) sanitized() Event {
	fix := func(s string) string { return strings.ToValidUTF8(s, "�") }
	e.ID = fix(e.ID)
	e.ProjectID = fix(e.ProjectID)
	e.ActorType = ActorType(fix(string(e.ActorType)))
	e.ActorID = fix(e.ActorID)
	e.Action = fix(e.Action)
	e.ResourceType = fix(e.ResourceType)
	e.ResourceID = fix(e.ResourceID)
	e.Outcome = Outcome(fix(string(e.Outcome)))
	e.TraceID = fix(e.TraceID)
	e.RequestID = fix(e.RequestID)
	e.Metadata = fix(e.Metadata)
	return e
}

// projectIDPattern is the shape of projects.id (a Postgres UUID), which is also
// the shape of the internal Project's fixed ID.
var projectIDPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ValidProjectID reports whether id has the shape of a real Project ID. A
// sender that scopes an event by an ID the caller supplied (a refused caller
// controls it) records only when this holds: otherwise any principal could write
// events under arbitrary scopes, and so create junk rows, retention-cache keys
// and queue slots, just by being refused.
func ValidProjectID(id string) bool {
	return projectIDPattern.MatchString(id)
}
