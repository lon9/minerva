package audit

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// fakeSubmitter records what the handler hands to the batcher.
type fakeSubmitter struct {
	mu  sync.Mutex
	got [][]auditchrepo.Event
	err error
}

func (s *fakeSubmitter) Submit(_ context.Context, events []auditchrepo.Event) error {
	s.mu.Lock()
	s.got = append(s.got, events)
	err := s.err
	s.mu.Unlock()
	return err
}

func (s *fakeSubmitter) submitted() [][]auditchrepo.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]auditchrepo.Event(nil), s.got...)
}

type fakeResolver struct {
	classes map[string]string
	calls   map[string]int
}

func (r *fakeResolver) Resolve(_ context.Context, projectID string) string {
	if r.calls == nil {
		r.calls = map[string]int{}
	}
	r.calls[projectID]++
	if c, ok := r.classes[projectID]; ok {
		return c
	}
	return "90d"
}

// ulid returns a valid, distinct ULID-shaped ID for n (n < 1e9).
func ulid(n int) string { return fmt.Sprintf("01ARZ3NDEKTSV4RRF%09d", n) }

func eventWith(n int, mutate func(*auditv1.AuditEvent)) *auditv1.AuditEvent {
	e := validEvent()
	e.AuditEventId = ulid(n)
	if mutate != nil {
		mutate(e)
	}
	return e
}

type serverFixture struct {
	srv       *IngestServer
	submitter *fakeSubmitter
	resolver  *fakeResolver
	metrics   *fakeMetrics
}

func newServerFixture(limit RateLimitConfig) *serverFixture {
	f := &serverFixture{submitter: &fakeSubmitter{}, resolver: &fakeResolver{}, metrics: &fakeMetrics{}}
	limit.Now = func() time.Time { return validationNow }
	f.srv = NewIngestServer(IngestDeps{
		Submitter:           f.submitter,
		Retention:           f.resolver,
		Limiter:             NewRateLimiter(limit),
		Metrics:             f.metrics,
		Now:                 func() time.Time { return validationNow },
		MaxEventsPerRequest: 100,
	})
	return f
}

func (f *serverFixture) record(t testing.TB, events ...*auditv1.AuditEvent) (*auditv1.RecordEventsResponse, error) {
	return f.srv.RecordEvents(connecttest.WithRequest(t, context.Background(), &auditv1.RecordEventsRequest{Events: events}))
}

func statuses(resp *auditv1.RecordEventsResponse) []auditv1.EventStatus {
	out := make([]auditv1.EventStatus, len(resp.GetResults()))
	for i, r := range resp.GetResults() {
		out[i] = r.GetStatus()
	}
	return out
}

func TestRecordEventsAcceptsValidEventsAndStoresThemConverted(t *testing.T) {
	// Arrange
	f := newServerFixture(RateLimitConfig{})
	f.resolver.classes = map[string]string{"proj-1": "365d"}
	e := eventWith(1, func(e *auditv1.AuditEvent) {
		e.RecordTime = timestamppb.New(validationNow.AddDate(-9, 0, 0)) // must be ignored
		e.TraceId, e.RequestId = "trace-1", "req-1"
	})

	// Act
	resp, err := f.record(t, e)

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents() = %v", err)
	}
	if got := statuses(resp); len(got) != 1 || got[0] != auditv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Fatalf("statuses = %v, want [ACCEPTED]", got)
	}
	if resp.Results[0].AuditEventId != e.AuditEventId {
		t.Errorf("result event_id = %q, want %q", resp.Results[0].AuditEventId, e.AuditEventId)
	}
	batches := f.submitter.submitted()
	if len(batches) != 1 || len(batches[0]) != 1 {
		t.Fatalf("submitted = %+v, want one batch of one event", batches)
	}
	want := auditchrepo.Event{
		ID: e.AuditEventId, ProjectID: "proj-1", OccurredAt: e.OccurTime.AsTime(),
		ActorType: "user", ActorID: "user-1", Action: "iam.rolebindings.create",
		ResourceType: "role_binding", ResourceID: "rb-1", Outcome: "success",
		RetentionClass: "365d", SourceService: "iam-admin", TraceID: "trace-1", RequestID: "req-1",
		Metadata: `{"role":"admin"}`,
	}
	if got := batches[0][0]; got != want {
		t.Errorf("stored event = %+v, want %+v", got, want)
	}
	if n := f.metrics.acceptedFor("iam-admin"); n != 1 {
		t.Errorf("accepted metric = %d, want 1", n)
	}
}

func TestRecordEventsMapsEnumsToTheStoredStrings(t *testing.T) {
	tests := []struct {
		actor       auditv1.ActorType
		outcome     auditv1.Outcome
		wantActor   string
		wantOutcome string
	}{
		{auditv1.ActorType_ACTOR_TYPE_USER, auditv1.Outcome_OUTCOME_SUCCESS, "user", "success"},
		{auditv1.ActorType_ACTOR_TYPE_SERVICE_ACCOUNT, auditv1.Outcome_OUTCOME_DENIED, "service_account", "denied"},
		{auditv1.ActorType_ACTOR_TYPE_OPERATOR, auditv1.Outcome_OUTCOME_ERROR, "operator", "error"},
	}
	for _, tt := range tests {
		t.Run(tt.wantActor+"/"+tt.wantOutcome, func(t *testing.T) {
			// Arrange
			f := newServerFixture(RateLimitConfig{})

			// Act
			_, err := f.record(t, eventWith(1, func(e *auditv1.AuditEvent) { e.ActorType, e.Outcome = tt.actor, tt.outcome }))

			// Assert
			if err != nil {
				t.Fatalf("RecordEvents() = %v", err)
			}
			got := f.submitter.submitted()[0][0]
			if got.ActorType != tt.wantActor || got.Outcome != tt.wantOutcome {
				t.Errorf("stored (%q, %q), want (%q, %q)", got.ActorType, got.Outcome, tt.wantActor, tt.wantOutcome)
			}
		})
	}
}

func TestRecordEventsReportsValidationFailuresPerEvent(t *testing.T) {
	// Arrange: a bad event must not sink its neighbours, and the response keeps request order.
	f := newServerFixture(RateLimitConfig{})
	good1 := eventWith(1, nil)
	bad := eventWith(2, func(e *auditv1.AuditEvent) { e.Action = "" })
	good2 := eventWith(3, nil)

	// Act
	resp, err := f.record(t, good1, bad, good2)

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents() = %v", err)
	}
	want := []auditv1.EventStatus{
		auditv1.EventStatus_EVENT_STATUS_ACCEPTED,
		auditv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION,
		auditv1.EventStatus_EVENT_STATUS_ACCEPTED,
	}
	if got := statuses(resp); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("statuses = %v, want %v", got, want)
	}
	if resp.Results[1].Reason == "" || resp.Results[1].AuditEventId != bad.AuditEventId {
		t.Errorf("rejected result = %+v, want the event id and a reason", resp.Results[1])
	}
	if batches := f.submitter.submitted(); len(batches) != 1 || len(batches[0]) != 2 {
		t.Errorf("submitted = %+v, want one batch of the 2 valid events", batches)
	}
	if n := f.metrics.rejectedFor("iam-admin", reasonMissingField); n != 1 {
		t.Errorf("rejected metric = %d, want 1", n)
	}
}

func TestRecordEventsWithOnlyInvalidEventsSubmitsNothing(t *testing.T) {
	// Arrange
	f := newServerFixture(RateLimitConfig{})

	// Act
	resp, err := f.record(t, eventWith(1, func(e *auditv1.AuditEvent) { e.Outcome = auditv1.Outcome_OUTCOME_UNSPECIFIED }))

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents() = %v", err)
	}
	if got := statuses(resp); len(got) != 1 || got[0] != auditv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION {
		t.Errorf("statuses = %v, want [REJECTED_VALIDATION]", got)
	}
	if n := len(f.submitter.submitted()); n != 0 {
		t.Errorf("Submit called %d times, want 0", n)
	}
}

// audit-log-design.md 4.1節: an event outside the window would land in an
// expired partition, so it is refused rather than stored.
func TestRecordEventsRejectsEventsOutsideTheOccurredAtWindow(t *testing.T) {
	// Arrange
	f := newServerFixture(RateLimitConfig{})
	stale := eventWith(1, func(e *auditv1.AuditEvent) {
		e.OccurTime = timestamppb.New(validationNow.Add(-8 * 24 * time.Hour))
	})
	future := eventWith(2, func(e *auditv1.AuditEvent) {
		e.OccurTime = timestamppb.New(validationNow.Add(10 * time.Minute))
	})
	inside := eventWith(3, func(e *auditv1.AuditEvent) {
		e.OccurTime = timestamppb.New(validationNow.Add(-6 * 24 * time.Hour))
	})

	// Act
	resp, err := f.record(t, stale, future, inside)

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents() = %v", err)
	}
	want := []auditv1.EventStatus{
		auditv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION,
		auditv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION,
		auditv1.EventStatus_EVENT_STATUS_ACCEPTED,
	}
	if got := statuses(resp); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("statuses = %v, want %v", got, want)
	}
	if n := f.metrics.rejectedFor("iam-admin", reasonOccurredAtWindow); n != 2 {
		t.Errorf("occurred_at_window rejections = %d, want 2", n)
	}
}

func TestRecordEventsEmptyRequestIsANoOp(t *testing.T) {
	// Arrange
	f := newServerFixture(RateLimitConfig{})

	// Act
	resp, err := f.record(t)

	// Assert
	if err != nil || len(resp.GetResults()) != 0 {
		t.Errorf("RecordEvents() = (%v, %v), want an empty response", resp, err)
	}
	if n := len(f.submitter.submitted()); n != 0 {
		t.Errorf("Submit called %d times, want 0", n)
	}
}

func TestRecordEventsRefusesAnOversizedRequest(t *testing.T) {
	// Arrange
	f := newServerFixture(RateLimitConfig{})
	events := make([]*auditv1.AuditEvent, 101)
	for i := range events {
		events[i] = eventWith(i, nil)
	}

	// Act
	_, err := f.record(t, events...)

	// Assert
	if got := status.Code(err); got != codes.InvalidArgument {
		t.Errorf("code = %v, want InvalidArgument", got)
	}
}

func TestRecordEventsResolvesTheRetentionClassOncePerProject(t *testing.T) {
	// Arrange
	f := newServerFixture(RateLimitConfig{})
	f.resolver.classes = map[string]string{"proj-a": "30d", "proj-b": "365d"}
	inA := func(e *auditv1.AuditEvent) { e.ProjectId = "proj-a" }
	inB := func(e *auditv1.AuditEvent) { e.ProjectId = "proj-b" }

	// Act
	_, err := f.record(t, eventWith(1, inA), eventWith(2, inB), eventWith(3, inA))

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents() = %v", err)
	}
	if f.resolver.calls["proj-a"] != 1 || f.resolver.calls["proj-b"] != 1 {
		t.Errorf("resolve calls = %v, want one per project", f.resolver.calls)
	}
	got := f.submitter.submitted()[0]
	if got[0].RetentionClass != "30d" || got[1].RetentionClass != "365d" || got[2].RetentionClass != "30d" {
		t.Errorf("retention classes = %q %q %q, want 30d 365d 30d", got[0].RetentionClass, got[1].RetentionClass, got[2].RetentionClass)
	}
}

// audit-log-design.md 6章: a source over its limit gets RESOURCE_EXHAUSTED and
// another source is unaffected.
func TestRecordEventsRateLimitsPerSourceService(t *testing.T) {
	// Arrange
	f := newServerFixture(RateLimitConfig{EventsPerSecond: 1, Burst: 2})
	noisy := func(e *auditv1.AuditEvent) { e.SourceService = "noisy" }
	quiet := func(e *auditv1.AuditEvent) { e.SourceService = "quiet" }

	// Act
	_, first := f.record(t, eventWith(1, noisy), eventWith(2, noisy))
	_, second := f.record(t, eventWith(3, noisy))
	_, other := f.record(t, eventWith(4, quiet), eventWith(5, quiet))

	// Assert
	if first != nil {
		t.Fatalf("first request = %v, want nil (within the burst)", first)
	}
	if got := status.Code(second); got != codes.ResourceExhausted {
		t.Errorf("over-limit request code = %v, want ResourceExhausted", got)
	}
	if other != nil {
		t.Errorf("other source's request = %v, want nil: its budget is separate", other)
	}
	if n := f.metrics.rateLimitedFor("noisy"); n != 1 {
		t.Errorf("rate-limited metric = %d, want 1", n)
	}
	if n := len(f.submitter.submitted()); n != 2 {
		t.Errorf("Submit called %d times, want 2 (the refused request is not submitted)", n)
	}
}

func TestRecordEventsMapsCommitFailuresToStatusCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want codes.Code
	}{
		{"queue full", ErrOverloaded, codes.ResourceExhausted},
		{"shutting down", ErrClosed, codes.Unavailable},
		{"clickhouse unavailable", fmt.Errorf("%w: boom", ErrCommitFailed), codes.Unavailable},
		{"permanent store error", fmt.Errorf("%w: %w", ErrCommitFailed, auditchrepo.ErrInvalidEvent), codes.Internal},
		{"caller cancelled", context.Canceled, codes.Canceled},
		{"caller deadline", context.DeadlineExceeded, codes.DeadlineExceeded},
		{"unexpected", errors.New("surprise"), codes.Internal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			f := newServerFixture(RateLimitConfig{})
			f.submitter.err = tt.err

			// Act
			resp, err := f.record(t, eventWith(1, nil))

			// Assert
			if got := status.Code(err); got != tt.want {
				t.Errorf("code = %v, want %v (resp %v)", got, tt.want, resp)
			}
			if n := f.metrics.acceptedFor("iam-admin"); n != 0 {
				t.Errorf("accepted metric = %d, want 0: nothing was committed", n)
			}
		})
	}
}

// audit-log-design.md 4.2節: an unreadable policy store must not stop
// recording; the event is accepted under the default class and the fallback is
// counted.
func TestRecordEventsStillAcceptsWhenThePolicyStoreIsDown(t *testing.T) {
	// Arrange
	metrics := &fakeMetrics{}
	submitter := &fakeSubmitter{}
	resolver := NewRetentionResolver(&fakePolicyReader{err: errors.New("postgres down")}, metrics,
		RetentionConfig{Now: func() time.Time { return validationNow }})
	srv := NewIngestServer(IngestDeps{
		Submitter: submitter, Retention: resolver, Limiter: NewRateLimiter(RateLimitConfig{}),
		Metrics: metrics, Now: func() time.Time { return validationNow }, MaxEventsPerRequest: 100,
	})

	// Act
	resp, err := srv.RecordEvents(connecttest.WithRequest(t, context.Background(), &auditv1.RecordEventsRequest{Events: []*auditv1.AuditEvent{eventWith(1, nil)}}))

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents() = %v, want success despite the policy store outage", err)
	}
	if got := statuses(resp); got[0] != auditv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Errorf("status = %v, want ACCEPTED", got[0])
	}
	if got := submitter.submitted()[0][0].RetentionClass; got != auditrepo.DefaultRetentionClass {
		t.Errorf("retention_class = %q, want the default %q", got, auditrepo.DefaultRetentionClass)
	}
	if n := metrics.fallbacks(); n != 1 {
		t.Errorf("fallback metric = %d, want 1", n)
	}
}

func TestRecordEventsRejectsAnImplausibleSourceNameUnderASafeLabel(t *testing.T) {
	// Arrange: source_service is unauthenticated until Phase 6 and is stored
	// as-is in a LowCardinality column, so a name that is not a service name is
	// refused, and its metric label is the fixed "unknown", never the raw value.
	f := newServerFixture(RateLimitConfig{})
	weird := eventWith(1, func(e *auditv1.AuditEvent) { e.SourceService = "Evil Service/\n" + string(make([]byte, 200)) })

	// Act
	resp, err := f.record(t, weird)

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents() = %v", err)
	}
	if got := statuses(resp); got[0] != auditv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION {
		t.Errorf("status = %v, want REJECTED_VALIDATION", got[0])
	}
	if n := f.metrics.rejectedFor(unknownSource, reasonInvalidField); n != 1 {
		t.Errorf("rejected under %q = %d, want 1", unknownSource, n)
	}
	if n := len(f.submitter.submitted()); n != 0 {
		t.Errorf("Submit called %d times, want 0", n)
	}
}
