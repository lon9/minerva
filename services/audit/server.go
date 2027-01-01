package audit

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/db/auditchrepo"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

const (
	// DefaultMaxEventsPerRequest caps one RecordEvents call. It must not exceed
	// the rate limiter's burst, or a full request could never be admitted.
	DefaultMaxEventsPerRequest = 1000

	// unknownSource labels events whose source_service is not a plausible
	// service name. NewIngestAuthInterceptor already requires source_service to
	// equal the authenticated service, so this is defense in depth for a handler
	// reached some other way: a value must not mint metric label values or
	// rate-limit buckets.
	unknownSource = "unknown"

	// maxLoggedRejections bounds the event IDs listed in one rejection log line.
	maxLoggedRejections = 10
)

var sourceNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// EventSubmitter commits events to ClickHouse and returns once they are stored.
// *Batcher satisfies it.
type EventSubmitter interface {
	Submit(ctx context.Context, events []auditchrepo.Event) error
}

// ClassResolver decides a Project's retention_class. *RetentionResolver
// satisfies it.
type ClassResolver interface {
	Resolve(ctx context.Context, projectID string) string
}

// SourceLimiter admits or refuses n events from one source_service.
// *RateLimiter satisfies it.
type SourceLimiter interface {
	Allow(source string, n int) bool
}

// IngestDeps are the collaborators of IngestServer.
type IngestDeps struct {
	Submitter EventSubmitter
	Retention ClassResolver
	Limiter   SourceLimiter
	Metrics   Metrics
	Logger    *slog.Logger
	// Now is the clock the occurred_at window is measured against; time.Now when nil.
	Now func() time.Time
	// MaxEventsPerRequest defaults to DefaultMaxEventsPerRequest.
	MaxEventsPerRequest int
}

// IngestServer implements AuditIngestService (audit-log-design.md 5章・6章): it
// validates each event, applies the per-source rate limit, stamps the
// retention_class, and answers once the events are committed (group commit).
type IngestServer struct {
	auditv1.UnimplementedAuditIngestServiceServer
	deps IngestDeps
}

func NewIngestServer(deps IngestDeps) *IngestServer {
	if deps.Now == nil {
		deps.Now = time.Now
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

// RecordEvents validates and commits a batch of events. A validation failure is
// reported for that event only (REJECTED_VALIDATION, never resent); the rest
// are committed. Failures that a resend can cure (rate limit, queue full,
// ClickHouse down) fail the whole call with a gRPC status, and nothing in it is
// acknowledged.
func (s *IngestServer) RecordEvents(ctx context.Context, req *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error) {
	events := req.GetEvents()
	if len(events) == 0 {
		return &auditv1.RecordEventsResponse{}, nil
	}
	if len(events) > s.deps.MaxEventsPerRequest {
		return nil, status.Errorf(codes.InvalidArgument, "at most %d events per request, got %d", s.deps.MaxEventsPerRequest, len(events))
	}

	results, valid := s.validate(ctx, events)
	if len(valid) == 0 {
		return &auditv1.RecordEventsResponse{Results: results}, nil
	}
	if err := s.admit(ctx, events, valid); err != nil {
		return nil, err
	}

	stored := s.toStoreEvents(ctx, events, valid)
	if err := s.deps.Submitter.Submit(ctx, stored); err != nil {
		return nil, s.submitStatus(ctx, err, len(stored))
	}

	accepted := map[string]int{}
	for _, i := range valid {
		results[i] = &auditv1.EventResult{AuditEventId: events[i].GetAuditEventId(), Status: auditv1.EventStatus_EVENT_STATUS_ACCEPTED}
		accepted[sourceLabel(events[i])]++
	}
	for source, n := range accepted {
		s.deps.Metrics.EventsAccepted(ctx, source, n)
	}
	return &auditv1.RecordEventsResponse{Results: results}, nil
}

// validate fills a REJECTED_VALIDATION result for every invalid event and
// returns the indexes of the valid ones. Rejections are counted per
// (source, reason) and logged once per request, listing the event IDs so a
// dropped event is never silent (6章).
func (s *IngestServer) validate(ctx context.Context, events []*auditv1.AuditEvent) ([]*auditv1.EventResult, []int) {
	type key struct{ source, reason string }
	now := s.deps.Now()
	results := make([]*auditv1.EventResult, len(events))
	valid := make([]int, 0, len(events))
	rejected := map[key]int{}
	var rejectedIDs []string

	for i, e := range events {
		err := validateEvent(e, now)
		if err == nil {
			valid = append(valid, i)
			continue
		}
		reason := "invalid"
		if rej, ok := errors.AsType[*rejection](err); ok {
			reason = rej.Reason
		}
		results[i] = &auditv1.EventResult{
			AuditEventId: e.GetAuditEventId(),
			Status:       auditv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION,
			Reason:       err.Error(),
		}
		rejected[key{sourceLabel(e), reason}]++
		if len(rejectedIDs) < maxLoggedRejections {
			rejectedIDs = append(rejectedIDs, e.GetAuditEventId())
		}
	}
	for k, n := range rejected {
		s.deps.Metrics.EventsRejected(ctx, k.source, k.reason, n)
	}
	if len(rejectedIDs) > 0 {
		s.deps.Logger.WarnContext(ctx, "audit-writer: events rejected by validation",
			"rejected", len(events)-len(valid), "event_ids", rejectedIDs)
	}
	return results, valid
}

// admit applies the per-source_service rate limit to the valid events. A source
// over its budget fails the whole request with RESOURCE_EXHAUSTED so the sender
// backs off and resends; other sources are unaffected (6章).
func (s *IngestServer) admit(ctx context.Context, events []*auditv1.AuditEvent, valid []int) error {
	perSource := map[string]int{}
	var order []string
	for _, i := range valid {
		src := sourceLabel(events[i])
		if _, seen := perSource[src]; !seen {
			order = append(order, src)
		}
		perSource[src]++
	}
	for _, src := range order {
		if !s.deps.Limiter.Allow(src, perSource[src]) {
			s.deps.Metrics.RateLimited(ctx, src, perSource[src])
			return status.Errorf(codes.ResourceExhausted, "source_service %q is over its ingest rate limit", src)
		}
	}
	return nil
}

// toStoreEvents converts the valid events to ClickHouse rows, stamping each with
// its Project's retention_class (resolved once per project). recorded_at is not
// set: ClickHouse assigns it when the row is written.
func (s *IngestServer) toStoreEvents(ctx context.Context, events []*auditv1.AuditEvent, valid []int) []auditchrepo.Event {
	classes := map[string]string{}
	out := make([]auditchrepo.Event, 0, len(valid))
	for _, i := range valid {
		e := events[i]
		class, ok := classes[e.GetProjectId()]
		if !ok {
			class = s.deps.Retention.Resolve(ctx, e.GetProjectId())
			classes[e.GetProjectId()] = class
		}
		out = append(out, auditchrepo.Event{
			ID:             e.GetAuditEventId(),
			ProjectID:      e.GetProjectId(),
			OccurredAt:     e.GetOccurTime().AsTime(),
			ActorType:      actorTypeName(e.GetActorType()),
			ActorID:        e.GetActorId(),
			Action:         e.GetAction(),
			ResourceType:   e.GetResourceType(),
			ResourceID:     e.GetResourceId(),
			Outcome:        outcomeName(e.GetOutcome()),
			RetentionClass: class,
			SourceService:  e.GetSourceService(),
			TraceID:        e.GetTraceId(),
			RequestID:      e.GetRequestId(),
			Metadata:       e.GetMetadata(),
		})
	}
	return out
}

// submitStatus maps a commit failure to a gRPC status. Details of the
// underlying ClickHouse error stay in the server log, not in the response.
func (s *IngestServer) submitStatus(ctx context.Context, err error, events int) error {
	switch {
	case errors.Is(err, ErrOverloaded):
		return status.Error(codes.ResourceExhausted, "ingest queue is full, retry with backoff")
	case errors.Is(err, ErrClosed):
		return status.Error(codes.Unavailable, "audit-writer is shutting down")
	case errors.Is(err, auditchrepo.ErrInvalidEvent), errors.Is(err, auditchrepo.ErrDedupTokenRequired):
		// Permanent: the batcher already gave up retrying (isPermanent in
		// batcher.go). Returning Unavailable here would tell the sender to
		// resend the same poison event forever. Internal instead lets
		// pkg/auditlog's transport treat it as "suspect" and isolate it by
		// splitting the batch, instead of retrying it unbounded.
		s.deps.Logger.ErrorContext(ctx, "audit-writer: batch rejected by the store, not retryable", "events", events, "error", err)
		return status.Error(codes.Internal, "the batch was rejected by the store")
	case errors.Is(err, ErrCommitFailed):
		s.deps.Logger.ErrorContext(ctx, "audit-writer: batch abandoned, sender will resend", "events", events, "error", err)
		return status.Error(codes.Unavailable, "could not commit the events, retry")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	default:
		s.deps.Logger.ErrorContext(ctx, "audit-writer: unexpected commit error", "events", events, "error", err)
		return status.Error(codes.Internal, "internal error")
	}
}

// sourceLabel returns e's source_service if it looks like a service name, else
// unknownSource.
func sourceLabel(e *auditv1.AuditEvent) string {
	if s := e.GetSourceService(); sourceNamePattern.MatchString(s) {
		return s
	}
	return unknownSource
}

func actorTypeName(t auditv1.ActorType) string {
	switch t {
	case auditv1.ActorType_ACTOR_TYPE_USER:
		return "user"
	case auditv1.ActorType_ACTOR_TYPE_SERVICE_ACCOUNT:
		return "service_account"
	case auditv1.ActorType_ACTOR_TYPE_OPERATOR:
		return "operator"
	}
	return ""
}

func outcomeName(o auditv1.Outcome) string {
	switch o {
	case auditv1.Outcome_OUTCOME_SUCCESS:
		return "success"
	case auditv1.Outcome_OUTCOME_DENIED:
		return "denied"
	case auditv1.Outcome_OUTCOME_ERROR:
		return "error"
	}
	return ""
}
