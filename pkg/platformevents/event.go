// Package platformevents is the sending side of Notification Service's
// ingest path (notification-service-design.md 3章, ADR-0053). A service
// publishes notification events with Client.Record; the client buffers them
// in a bounded in-process queue and a background goroutine sends them in
// batches to notification-worker, resending each batch with exponential
// backoff until the worker answers for it.
//
// It is modeled on pkg/auditlog (design doc 3章: "pkg/platformeventsはpkg/auditlogと
// 同型"), simplified where the design explicitly allows it: there is no
// per-outcome drop priority, because a lost notification does not affect the
// correctness of any business transaction (design doc 3.2節).
//
// Record never blocks on the worker and never fails the caller. The price is
// an accepted loss window (queue overflow, a crash with events queued, an
// outage longer than the queue can absorb), which is counted in the drop
// metrics rather than hidden.
package platformevents

import (
	"regexp"
	"strings"
	"time"
)

// Scope is the breadth of an event's delivery (paas.notification.v1.Scope,
// design doc 3.3節/4章).
type Scope string

const (
	ScopePrincipal Scope = "PRINCIPAL"
	ScopeProject   Scope = "PROJECT"
	ScopeGlobal    Scope = "GLOBAL"
	ScopeOperator  Scope = "OPERATOR"
)

// Severity is a sending service's self-reported importance for an event
// (paas.notification.v1.Severity). Like EventType, notification-worker
// never validates what it means - only that it is one of these three.
type Severity string

const (
	SeverityInfo    Severity = "INFO"
	SeverityWarning Severity = "WARNING"
	SeverityError   Severity = "ERROR"
)

// Event is one notification event as a sending service describes it (design
// doc 3.1節). ID, EventType, Scope and OccurredAt are always required;
// ProjectID is required (and only meaningful) for ScopeProject, PrincipalID
// for ScopePrincipal. source_service is not a field here: notification-worker
// determines it from the authenticated connection, never from the sender's
// input (mirrors pkg/auditlog.Event).
type Event struct {
	// ID is a ULID. Left empty, the client generates one when the event is
	// recorded. A caller that retries the same operation must reuse the ID so
	// notification-worker's deduplication can recognise the repeat.
	ID        string
	EventType string
	Scope     Scope
	// Severity is required, like EventType and Scope.
	Severity Severity
	// ProjectID is required for ScopeProject, ignored otherwise.
	ProjectID string
	// PrincipalID is required for ScopePrincipal, ignored otherwise.
	PrincipalID string
	// OccurredAt is when the event happened. Left zero, it is the time of the
	// Record call.
	OccurredAt time.Time
	// Payload is event-specific JSON text, shown as-is by the Web Console.
	Payload string
}

// eventOverhead is the fixed cost added to an event's string lengths when
// estimating its encoded size: the timestamp, the enum and field tags.
const eventOverhead = 96

// approxSize estimates the event's size on the wire. It is used only to keep a
// batch under the gRPC message limit, so it errs on the small side of exact.
func (e Event) approxSize() int {
	return eventOverhead + len(e.ID) + len(e.EventType) + len(e.Scope) + len(e.Severity) +
		len(e.ProjectID) + len(e.PrincipalID) + len(e.Payload)
}

// sanitized returns e with every invalid UTF-8 byte in its string fields
// replaced by U+FFFD. Protobuf refuses to marshal a string with a bad byte, so
// one such byte (say, in a payload a caller controls) would otherwise make
// every request holding the event fail, and stop all delivery behind it.
func (e Event) sanitized() Event {
	fix := func(s string) string { return strings.ToValidUTF8(s, "�") }
	e.ID = fix(e.ID)
	e.EventType = fix(e.EventType)
	e.Scope = Scope(fix(string(e.Scope)))
	e.Severity = Severity(fix(string(e.Severity)))
	e.ProjectID = fix(e.ProjectID)
	e.PrincipalID = fix(e.PrincipalID)
	e.Payload = fix(e.Payload)
	return e
}

// projectIDPattern is the shape of projects.id (a Postgres UUID).
var projectIDPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ValidProjectID reports whether id has the shape of a real Project ID.
func ValidProjectID(id string) bool {
	return projectIDPattern.MatchString(id)
}
