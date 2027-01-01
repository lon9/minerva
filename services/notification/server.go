package notification

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/db/notificationrepo"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// DefaultMaxEventsPerRequest caps one PublishEvents call.
const DefaultMaxEventsPerRequest = 1000

// EventStore commits a batch of notification_events rows in one round trip.
// *notificationrepo.EventRepository satisfies it. CreateBatch returns a
// slice parallel to events reporting, per event, what happened to it:
//   - EventStored: newly stored; IngestServer notifies and fans it out.
//   - EventDuplicate: an idempotent resend, not a failure (design doc 3.2節);
//     it skips that event's real-time Notify but still runs FanOut for it.
//   - EventDropped: it belongs to a project the deletion cascade already
//     removed. It is acknowledged (a resend could never succeed) but neither
//     notified nor fanned out - the event does not exist, and the project's
//     IAM data may be gone too.
type EventStore interface {
	CreateBatch(ctx context.Context, events []notificationrepo.Event) (outcomes []notificationrepo.EventOutcome, err error)
}

// IngestDeps are the collaborators of IngestServer.
type IngestDeps struct {
	Store EventStore
	// FanOutQueued marks every stored PROJECT/OPERATOR scope event as
	// awaiting fan-out, for FanOutWorker to resolve its recipients afterwards
	// (design doc 4章). PublishEvents itself never calls IAM: resolving a large
	// Project's recipients takes seconds. Left false, a worker not yet wired
	// with IAM Admin/Authz/Platform Admin clients still stores
	// notification_events (Phase 3 behavior) rather than failing to start, and
	// leaves nothing pending that no FanOutWorker would drain.
	FanOutQueued bool
	// Notify issues a real-time wake for PRINCIPAL/GLOBAL scope events, whose
	// sole recipient(s) are already known here without calling IAM (design
	// doc 6章). PROJECT/OPERATOR scope recipients are notified by FanOutWorker
	// instead, once it has resolved them. Defaults to a no-op.
	Notify  Notifier
	Metrics Metrics
	Logger  *slog.Logger
	// MaxEventsPerRequest defaults to DefaultMaxEventsPerRequest.
	MaxEventsPerRequest int
}

// IngestServer implements NotificationIngestService (design doc 3章): it
// validates each event, stores the accepted ones, and resolves/persists
// their recipients (design doc 4章), stamping every one with the
// source_service NewIngestAuthInterceptor authenticated the call as.
type IngestServer struct {
	notificationv1.UnimplementedNotificationIngestServiceServer
	deps IngestDeps
}

// NewIngestServer wires an IngestServer. Store is required (a nil one
// panics): a server with no place to write accepted events must not start.
func NewIngestServer(deps IngestDeps) *IngestServer {
	if deps.Store == nil {
		panic("notification: NewIngestServer requires an EventStore")
	}
	if deps.Notify == nil {
		deps.Notify = nopNotifier{}
	}
	if deps.Metrics == nil {
		deps.Metrics = nopMetrics{}
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.MaxEventsPerRequest <= 0 {
		deps.MaxEventsPerRequest = DefaultMaxEventsPerRequest
	}
	return &IngestServer{deps: deps}
}

// PublishEvents validates and stores a batch of events (at-least-once,
// design doc 3.2節). A validation failure is reported for that event only
// (REJECTED_VALIDATION, never resent); the rest are stored. A duplicate ID
// (a resend of an event already stored) is reported ACCEPTED, not an error,
// so the sender's retry completes normally. A store failure that is not a
// duplicate aborts the whole call with Internal: the sender resends the
// batch, and the events already committed are then seen as duplicates and
// accepted, so nothing is written twice.
func (s *IngestServer) PublishEvents(ctx context.Context, req *notificationv1.PublishEventsRequest) (*notificationv1.PublishEventsResponse, error) {
	events := req.GetEvents()
	if len(events) == 0 {
		return &notificationv1.PublishEventsResponse{}, nil
	}
	if len(events) > s.deps.MaxEventsPerRequest {
		return nil, status.Errorf(codes.InvalidArgument, "at most %d events per request, got %d", s.deps.MaxEventsPerRequest, len(events))
	}
	source, ok := serviceNameFromContext(ctx)
	if !ok {
		// NewIngestAuthInterceptor always sets this; reaching here means the
		// server was wired without it, which must fail closed rather than
		// store events under an empty/unknown source_service.
		s.deps.Logger.ErrorContext(ctx, "notification-worker: PublishEvents reached without an authenticated service name")
		return nil, status.Error(codes.Internal, "internal error")
	}

	results, valid := s.validate(ctx, source, events)
	accepted, err := s.store(ctx, source, events, valid, results)
	if err != nil {
		return nil, err
	}
	if accepted > 0 {
		s.deps.Metrics.EventsAccepted(ctx, source, accepted)
	}
	return &notificationv1.PublishEventsResponse{Results: results}, nil
}

// validate fills a REJECTED_VALIDATION result for every invalid event and
// returns the indexes of the valid ones, counting rejections per reason.
func (s *IngestServer) validate(ctx context.Context, source string, events []*notificationv1.NotificationEvent) ([]*notificationv1.EventResult, []int) {
	results := make([]*notificationv1.EventResult, len(events))
	valid := make([]int, 0, len(events))
	rejected := map[string]int{}
	for i, e := range events {
		err := validateEvent(e)
		if err == nil {
			valid = append(valid, i)
			continue
		}
		reason := "invalid"
		if rej, ok := errors.AsType[*rejection](err); ok {
			reason = rej.Reason
		}
		results[i] = &notificationv1.EventResult{NotificationEventId: e.GetNotificationEventId(), Status: notificationv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION, Reason: err.Error()}
		rejected[reason]++
	}
	for reason, n := range rejected {
		s.deps.Metrics.EventsRejected(ctx, source, reason, n)
	}
	return results, valid
}

// scopeName maps the proto enum to notification_events.scope's stored text
// (db/notification/migrations, notificationrepo.Event.Scope). e has already
// passed validateEvent's knownScope check, so the default case is
// unreachable in practice; it maps to "" rather than panicking; the Postgres
// column has no CHECK constraint on the value, so a bug here would corrupt a
// row instead of crashing the process.
func scopeName(s notificationv1.Scope) string {
	switch s {
	case notificationv1.Scope_SCOPE_PRINCIPAL:
		return "PRINCIPAL"
	case notificationv1.Scope_SCOPE_PROJECT:
		return "PROJECT"
	case notificationv1.Scope_SCOPE_GLOBAL:
		return "GLOBAL"
	case notificationv1.Scope_SCOPE_OPERATOR:
		return "OPERATOR"
	}
	return ""
}

// scopeFromName is scopeName's inverse, for QueryServer converting a stored
// notification_events.scope back to the wire enum. An unrecognized name (a
// bug elsewhere, since the column has no CHECK constraint) maps to
// SCOPE_UNSPECIFIED rather than panicking.
func scopeFromName(name string) notificationv1.Scope {
	switch name {
	case "PRINCIPAL":
		return notificationv1.Scope_SCOPE_PRINCIPAL
	case "PROJECT":
		return notificationv1.Scope_SCOPE_PROJECT
	case "GLOBAL":
		return notificationv1.Scope_SCOPE_GLOBAL
	case "OPERATOR":
		return notificationv1.Scope_SCOPE_OPERATOR
	}
	return notificationv1.Scope_SCOPE_UNSPECIFIED
}

// severityName is scopeName's counterpart for notification_events.severity.
// e has already passed validateEvent's knownSeverity check, so the default
// case is unreachable in practice.
func severityName(s notificationv1.Severity) string {
	switch s {
	case notificationv1.Severity_SEVERITY_INFO:
		return "INFO"
	case notificationv1.Severity_SEVERITY_WARNING:
		return "WARNING"
	case notificationv1.Severity_SEVERITY_ERROR:
		return "ERROR"
	}
	return ""
}

// severityFromName is severityName's inverse, for QueryServer converting a
// stored notification_events.severity back to the wire enum.
func severityFromName(name string) notificationv1.Severity {
	switch name {
	case "INFO":
		return notificationv1.Severity_SEVERITY_INFO
	case "WARNING":
		return notificationv1.Severity_SEVERITY_WARNING
	case "ERROR":
		return notificationv1.Severity_SEVERITY_ERROR
	}
	return notificationv1.Severity_SEVERITY_UNSPECIFIED
}

// store commits every valid event of one PublishEvents call in a single
// EventStore.CreateBatch round trip (the loadtest-notification-worker-publishevents record (git history)'s
// N+1 finding: one INSERT per event, in a loop, cost ~73x a single event's
// latency for 100 events). PROJECT/OPERATOR scope events are stored with
// FanOutPending (when FanOutQueued), and FanOutWorker resolves their
// recipients afterwards: the call never waits on IAM, so its latency no longer
// grows with the size of the Project (a 5,000-recipient Project took ~11s
// inline). The queue is the event row itself, so a sender's resend of an
// already stored event needs no special handling - it is a duplicate, the
// event is either still pending or already fanned out. It fills results[i]
// with an ACCEPTED status for every stored event (including duplicates) and
// returns how many were processed that way (matching the pre-batching
// EventsAccepted metric's meaning, which already counted idempotent duplicate
// resends as accepted) plus the storage error, if any - which aborts the whole
// call, and the sender's resend then sees the committed events as duplicates.
func (s *IngestServer) store(ctx context.Context, source string, events []*notificationv1.NotificationEvent, valid []int, results []*notificationv1.EventResult) (int, error) {
	if len(valid) == 0 {
		return 0, nil
	}
	rows := make([]notificationrepo.Event, len(valid))
	for j, i := range valid {
		rows[j] = eventRow(source, events[i])
		rows[j].FanOutPending = s.deps.FanOutQueued && needsFanOut(events[i].GetScope())
	}
	outcomes, err := s.deps.Store.CreateBatch(ctx, rows)
	if err != nil {
		s.deps.Logger.ErrorContext(ctx, "notification-worker: storing events failed", "count", len(rows), "error", err)
		return 0, status.Error(codes.Internal, "could not store the events, retry")
	}

	accepted := 0
	for j, i := range valid {
		e := events[i]
		if outcomes[j] == notificationrepo.EventDropped {
			// The project's notifications were already deleted: acknowledge so
			// the sender stops resending, but neither notify nor fan out.
			s.deps.Logger.InfoContext(ctx, "notification-worker: dropped an event of a deleted project", "event_id", e.GetNotificationEventId(), "project_id", e.GetProjectId(), "source_service", source)
			results[i] = &notificationv1.EventResult{NotificationEventId: e.GetNotificationEventId(), Status: notificationv1.EventStatus_EVENT_STATUS_ACCEPTED}
			continue
		}
		if outcomes[j] == notificationrepo.EventStored {
			// A resend of an already-stored event was already notified on
			// its first successful attempt; re-notifying would just be
			// redundant (Broker.Publish already coalesces bursts, but there
			// is no reason to call Postgres again).
			s.notifyDirect(ctx, e)
		}
		results[i] = &notificationv1.EventResult{NotificationEventId: e.GetNotificationEventId(), Status: notificationv1.EventStatus_EVENT_STATUS_ACCEPTED}
		accepted++
	}
	return accepted, nil
}

// needsFanOut reports whether a scope's recipients must be resolved through IAM
// (PROJECT: the Project's holders of the notification permission; OPERATOR:
// every Operator). PRINCIPAL and GLOBAL recipients are known without it.
func needsFanOut(scope notificationv1.Scope) bool {
	return scope == notificationv1.Scope_SCOPE_PROJECT || scope == notificationv1.Scope_SCOPE_OPERATOR
}

// eventRow builds the notification_events row for e, scoping
// ProjectID/PrincipalID to the field its Scope actually uses regardless of
// what else the request happened to carry (notificationrepo.Event's doc
// comment: the repository trusts the caller to enforce that pairing).
func eventRow(source string, e *notificationv1.NotificationEvent) notificationrepo.Event {
	// notification_events.payload is JSONB NOT NULL (db/notification
	// migrations 000001); "" is not valid JSON, so a sender that omits the
	// payload (validateEvent allows it) is stored as an empty JSON object.
	payload := e.GetPayload()
	if payload == "" {
		payload = "{}"
	}
	row := notificationrepo.Event{
		ID:            e.GetNotificationEventId(),
		EventType:     e.GetEventType(),
		SourceService: source,
		Scope:         scopeName(e.GetScope()),
		Severity:      severityName(e.GetSeverity()),
		OccurredAt:    e.GetOccurTime().AsTime(),
		Payload:       payload,
	}
	switch e.GetScope() {
	case notificationv1.Scope_SCOPE_PROJECT:
		projectID := e.GetProjectId()
		row.ProjectID = &projectID
	case notificationv1.Scope_SCOPE_PRINCIPAL:
		principalID := e.GetPrincipalId()
		row.PrincipalID = &principalID
	}
	return row
}

// notifyDirect issues a best-effort real-time wake for PRINCIPAL/GLOBAL
// scope events. PROJECT/OPERATOR scope is left to FanOutService, which
// notifies each recipient once it has actually resolved them (fanout.go). A
// Notify failure is logged, never surfaced to the sender: notification_events
// is the source of truth, so a missed wake only delays delivery
// (ListNotifications/reconnect still catches it up).
func (s *IngestServer) notifyDirect(ctx context.Context, e *notificationv1.NotificationEvent) {
	var recipient string
	switch e.GetScope() {
	case notificationv1.Scope_SCOPE_PRINCIPAL:
		recipient = e.GetPrincipalId()
	case notificationv1.Scope_SCOPE_GLOBAL:
		recipient = GlobalRecipient
	default:
		return
	}
	if err := s.deps.Notify.Notify(ctx, recipient); err != nil {
		s.deps.Logger.WarnContext(ctx, "notification-worker: real-time notify failed, watchers will catch up via reconnect", "event_id", e.GetNotificationEventId(), "error", err)
	}
}
