package auditlog

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// ingestServer is a programmable AuditIngestService. handle sees the 1-based
// call number; a nil handle accepts everything.
type ingestServer struct {
	auditv1.UnimplementedAuditIngestServiceServer
	mu       sync.Mutex
	requests []*auditv1.RecordEventsRequest
	headers  []metadata.MD
	callTime []time.Time
	handle   func(call int, req *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error)
}

func (s *ingestServer) RecordEvents(ctx context.Context, req *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.headers = append(s.headers, md)
	s.callTime = append(s.callTime, time.Now())
	call := len(s.requests)
	handle := s.handle
	s.mu.Unlock()
	if handle != nil {
		return handle(call, req)
	}
	return acceptAll(req), nil
}

func acceptAll(req *auditv1.RecordEventsRequest) *auditv1.RecordEventsResponse {
	resp := &auditv1.RecordEventsResponse{}
	for _, e := range req.Events {
		resp.Results = append(resp.Results, &auditv1.EventResult{AuditEventId: e.AuditEventId, Status: auditv1.EventStatus_EVENT_STATUS_ACCEPTED})
	}
	return resp
}

func (s *ingestServer) request(i int) *auditv1.RecordEventsRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[i]
}

func (s *ingestServer) header(i int) metadata.MD {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.headers[i]
}

func (s *ingestServer) callAt(i int) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.callTime[i]
}

func (s *ingestServer) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

// startIngest serves srv over an in-memory listener and returns the dial option
// that reaches it.
func startIngest(t *testing.T, srv *ingestServer) grpc.DialOption {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	gs := grpc.NewServer()
	auditv1.RegisterAuditIngestServiceServer(gs, srv)
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)
	return grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return lis.DialContext(ctx)
	})
}

func fastConfig(m Metrics) Config {
	return Config{
		SourceService:  "iam-admin",
		QueueSize:      100,
		BatchSize:      10,
		FlushInterval:  5 * time.Millisecond,
		RequestTimeout: time.Second,
		BackoffInitial: 10 * time.Millisecond,
		BackoffMax:     40 * time.Millisecond,
		Metrics:        m,
	}
}

func dialTest(t *testing.T, srv *ingestServer, cfg Config, extra ...grpc.DialOption) *Client {
	t.Helper()
	opts := append([]grpc.DialOption{startIngest(t, srv)}, extra...)
	c, err := Dial("passthrough:///bufnet", cfg, opts...)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(background(), 2*time.Second)
		defer cancel()
		_ = c.Shutdown(ctx)
	})
	return c
}

func TestDialSendsEventsAsProtoWithTheConfiguredSourceService(t *testing.T) {
	// Arrange
	srv := &ingestServer{}
	c := dialTest(t, srv, fastConfig(&fakeMetrics{}))
	occurred := time.Date(2026, 9, 21, 10, 0, 0, 123000000, time.UTC)

	// Act
	c.Record(background(), Event{
		ID:           "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		ProjectID:    "proj-1",
		OccurredAt:   occurred,
		ActorType:    ActorOperator,
		ActorID:      "user-7",
		Action:       "iam.rolebindings.create",
		ResourceType: "role_binding",
		ResourceID:   "rb-9",
		Outcome:      OutcomeDenied,
		TraceID:      "trace-1",
		RequestID:    "req-1",
		Metadata:     `{"role":"admin"}`,
	})
	flush(t, c)

	// Assert
	if srv.calls() != 1 || len(srv.request(0).Events) != 1 {
		t.Fatalf("server saw %d calls, want one call with one event", srv.calls())
	}
	got := srv.request(0).Events[0]
	want := &auditv1.AuditEvent{
		AuditEventId:  "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		ProjectId:     "proj-1",
		OccurTime:     timestamppb.New(occurred),
		ActorType:     auditv1.ActorType_ACTOR_TYPE_OPERATOR,
		ActorId:       "user-7",
		Action:        "iam.rolebindings.create",
		ResourceType:  "role_binding",
		ResourceId:    "rb-9",
		Outcome:       auditv1.Outcome_OUTCOME_DENIED,
		SourceService: "iam-admin",
		TraceId:       "trace-1",
		RequestId:     "req-1",
		Metadata:      `{"role":"admin"}`,
	}
	if got.AuditEventId != want.AuditEventId || got.ProjectId != want.ProjectId || !got.OccurTime.AsTime().Equal(occurred) ||
		got.ActorType != want.ActorType || got.ActorId != want.ActorId || got.Action != want.Action ||
		got.ResourceType != want.ResourceType || got.ResourceId != want.ResourceId || got.Outcome != want.Outcome ||
		got.SourceService != want.SourceService || got.TraceId != want.TraceId || got.RequestId != want.RequestId ||
		got.Metadata != want.Metadata {
		t.Fatalf("server received %v\nwant %v", got, want)
	}
	if got.RecordTime != nil {
		t.Errorf("recorded_at = %v; the writer assigns it, the client must not", got.RecordTime)
	}
}

func TestEnumMappingCoversEveryValueAndMapsUnknownsToUnspecified(t *testing.T) {
	cases := []struct {
		name      string
		outcome   Outcome
		actor     ActorType
		wantOut   auditv1.Outcome
		wantActor auditv1.ActorType
	}{
		{"success user", OutcomeSuccess, ActorUser, auditv1.Outcome_OUTCOME_SUCCESS, auditv1.ActorType_ACTOR_TYPE_USER},
		{"denied service account", OutcomeDenied, ActorServiceAccount, auditv1.Outcome_OUTCOME_DENIED, auditv1.ActorType_ACTOR_TYPE_SERVICE_ACCOUNT},
		{"error operator", OutcomeError, ActorOperator, auditv1.Outcome_OUTCOME_ERROR, auditv1.ActorType_ACTOR_TYPE_OPERATOR},
		{"unknown values", "bogus", "bogus", auditv1.Outcome_OUTCOME_UNSPECIFIED, auditv1.ActorType_ACTOR_TYPE_UNSPECIFIED},
		{"empty values", "", "", auditv1.Outcome_OUTCOME_UNSPECIFIED, auditv1.ActorType_ACTOR_TYPE_UNSPECIFIED},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got := toProto(Event{Outcome: tc.outcome, ActorType: tc.actor}, "iam-admin")

			// Assert
			if got.Outcome != tc.wantOut || got.ActorType != tc.wantActor {
				t.Fatalf("got outcome %v actor %v, want %v and %v", got.Outcome, got.ActorType, tc.wantOut, tc.wantActor)
			}
		})
	}
}

func TestDialCarriesThePerRPCCredentialsTheCallerSupplies(t *testing.T) {
	// Arrange: Phase 6 wires the sender's service-account token this way.
	srv := &ingestServer{}
	c := dialTest(t, srv, fastConfig(&fakeMetrics{}),
		grpc.WithPerRPCCredentials(bearer("ingest-token")))

	// Act
	c.Record(background(), evt("e1", OutcomeSuccess))
	flush(t, c)

	// Assert
	if got := srv.header(0).Get("authorization"); len(got) != 1 || got[0] != "Bearer ingest-token" {
		t.Fatalf("authorization = %v, want the bearer token", got)
	}
}

type bearer string

func (b bearer) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + string(b)}, nil
}
func (bearer) RequireTransportSecurity() bool { return false }

func TestDialCountsEventsTheWriterRejectedAndDoesNotResendThem(t *testing.T) {
	// Arrange
	srv := &ingestServer{handle: func(_ int, req *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error) {
		resp := acceptAll(req)
		resp.Results[1].Status = auditv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION
		resp.Results[1].Reason = "occurred_at_window"
		return resp, nil
	}}
	m := &fakeMetrics{}
	c := dialTest(t, srv, fastConfig(m))

	// Act
	c.Record(background(), evt("ok1", OutcomeSuccess))
	c.Record(background(), evt("bad", OutcomeDenied))
	flush(t, c)
	time.Sleep(30 * time.Millisecond)

	// Assert
	if srv.calls() != 1 {
		t.Fatalf("server saw %d calls, a rejected event must not be resent", srv.calls())
	}
	if m.sentCount() != 1 || m.rejectedCount(OutcomeDenied) != 1 {
		t.Fatalf("sent = %d, rejected(denied) = %d; want 1 and 1", m.sentCount(), m.rejectedCount(OutcomeDenied))
	}
}

func TestDialResendsAfterTransientStatusesAndBacksOffOnResourceExhausted(t *testing.T) {
	for _, code := range []codes.Code{codes.Unavailable, codes.ResourceExhausted, codes.DeadlineExceeded, codes.Internal, codes.Unauthenticated} {
		t.Run(code.String(), func(t *testing.T) {
			// Arrange: the writer refuses the first three tries, then recovers.
			srv := &ingestServer{handle: func(call int, req *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error) {
				if call <= 3 {
					return nil, status.Error(code, "try later")
				}
				return acceptAll(req), nil
			}}
			m := &fakeMetrics{}
			c := dialTest(t, srv, fastConfig(m))

			// Act
			c.Record(background(), evt("e1", OutcomeDenied))
			flush(t, c)

			// Assert
			if srv.calls() != 4 || m.sentCount() != 1 {
				t.Fatalf("calls = %d, sent = %d; want 4 and 1", srv.calls(), m.sentCount())
			}
			floors := []time.Duration{5 * time.Millisecond, 10 * time.Millisecond, 20 * time.Millisecond}
			for k, floor := range floors {
				if gap := srv.callAt(k + 1).Sub(srv.callAt(k)); gap < floor {
					t.Errorf("gap before retry %d = %v, want at least %v", k+1, gap, floor)
				}
			}
		})
	}
}

func TestDialDropsABatchTheWriterCallsMalformedInsteadOfResendingIt(t *testing.T) {
	for _, code := range []codes.Code{codes.InvalidArgument, codes.Unimplemented} {
		t.Run(code.String(), func(t *testing.T) {
			// Arrange
			srv := &ingestServer{handle: func(int, *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error) {
				return nil, status.Error(code, "no")
			}}
			m := &fakeMetrics{}
			c := dialTest(t, srv, fastConfig(m))

			// Act
			c.Record(background(), evt("e1", OutcomeError))
			flush(t, c)
			time.Sleep(30 * time.Millisecond)

			// Assert
			if srv.calls() != 1 {
				t.Fatalf("server saw %d calls, want exactly 1", srv.calls())
			}
			if m.droppedCount(OutcomeError, DropRefused) != 1 {
				t.Fatalf("dropped = %v, want the error event counted as refused", m.dropped)
			}
		})
	}
}

func TestDialTreatsAnUnknownEventStatusAsAFailureAndResends(t *testing.T) {
	// Arrange
	srv := &ingestServer{handle: func(call int, req *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error) {
		resp := acceptAll(req)
		if call == 1 {
			resp.Results[0].Status = auditv1.EventStatus_EVENT_STATUS_UNSPECIFIED
		}
		return resp, nil
	}}
	m := &fakeMetrics{}
	c := dialTest(t, srv, fastConfig(m))

	// Act
	c.Record(background(), evt("e1", OutcomeSuccess))
	flush(t, c)

	// Assert
	if srv.calls() != 2 || m.sentCount() != 1 {
		t.Fatalf("calls = %d, sent = %d; want 2 and 1", srv.calls(), m.sentCount())
	}
}

func TestDialTreatsAnAnswerForTheWrongEventAsAFailureAndResends(t *testing.T) {
	// Arrange
	srv := &ingestServer{handle: func(call int, req *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error) {
		resp := acceptAll(req)
		if call == 1 {
			resp.Results[0].AuditEventId = "someone-else"
		}
		return resp, nil
	}}
	c := dialTest(t, srv, fastConfig(&fakeMetrics{}))

	// Act
	c.Record(background(), evt("e1", OutcomeSuccess))
	flush(t, c)

	// Assert
	if srv.calls() != 2 {
		t.Fatalf("calls = %d, want the mismatched answer retried once", srv.calls())
	}
}

func TestShutdownClosesTheConnection(t *testing.T) {
	// Arrange
	c := dialTest(t, &ingestServer{}, fastConfig(&fakeMetrics{}))
	ctx, cancel := context.WithTimeout(background(), 2*time.Second)
	defer cancel()

	// Act
	err := c.Shutdown(ctx)

	// Assert
	if err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if state := c.tr.(*grpcTransport).conn.GetState(); state != connectivity.Shutdown {
		t.Fatalf("connection state = %v, want Shutdown", state)
	}
}

func TestDialRequiresASourceServiceAndLeavesNoConnectionBehind(t *testing.T) {
	// Act
	c, err := Dial("passthrough:///bufnet", Config{})

	// Assert
	if err == nil || c != nil {
		t.Fatalf("Dial without SourceService = %v, %v; want an error", c, err)
	}
}

func TestDialDeliversAnEventWithInvalidUTF8AndTheEventsBehindIt(t *testing.T) {
	// Arrange: gRPC refuses to marshal a string with a bad byte (codes.Internal), which used
	// to make the client resend the same doomed batch forever.
	srv := &ingestServer{}
	c := dialTest(t, srv, fastConfig(&fakeMetrics{}))

	// Act
	c.Record(background(), Event{ID: "bad", Outcome: OutcomeDenied, ActorID: "user\xff"})
	c.Record(background(), evt("good", OutcomeSuccess))
	flush(t, c)

	// Assert
	var got []*auditv1.AuditEvent
	for i := 0; i < srv.calls(); i++ {
		got = append(got, srv.request(i).Events...)
	}
	if len(got) != 2 || got[0].ActorId != "user\uFFFD" || got[1].AuditEventId != "good" {
		t.Fatalf("server received %v, want the sanitized bad event and the good one", got)
	}
}

func TestDialSplitsALargeBacklogIntoRequestsThatFitTheServersMessageLimit(t *testing.T) {
	// Arrange: 300 events with 16 KiB of metadata (the writer's per-event maximum) would make a
	// 4.9 MB request, over gRPC's 4 MiB default, so the writer answered ResourceExhausted forever.
	srv := &ingestServer{}
	cfg := fastConfig(&fakeMetrics{})
	cfg.QueueSize = 1000
	cfg.BatchSize = 300
	cfg.FlushInterval = time.Hour
	c := dialTest(t, srv, cfg)
	for range 300 {
		c.Record(background(), Event{Outcome: OutcomeSuccess, Metadata: strings.Repeat("m", 16*1024)})
	}

	// Act
	flush(t, c)

	// Assert
	total := 0
	for i := 0; i < srv.calls(); i++ {
		total += len(srv.request(i).Events)
	}
	if total != 300 || srv.calls() < 2 {
		t.Fatalf("server received %d events in %d calls, want all 300 over several calls", total, srv.calls())
	}
}

func TestDialSplitsABatchTheWriterFailsWithInternalAndDropsTheLoneOffender(t *testing.T) {
	// Arrange: the handler blows up on one event, whatever it is batched with.
	srv := &ingestServer{handle: func(_ int, req *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error) {
		for _, e := range req.Events {
			if e.AuditEventId == "poison" {
				return nil, status.Error(codes.Internal, "handler bug")
			}
		}
		return acceptAll(req), nil
	}}
	m := &fakeMetrics{}
	cfg := fastConfig(m)
	cfg.BatchSize = 3
	cfg.FlushInterval = time.Hour
	c := dialTest(t, srv, cfg)

	// Act
	c.Record(background(), evt("a", OutcomeSuccess))
	c.Record(background(), evt("poison", OutcomeError))
	c.Record(background(), evt("b", OutcomeSuccess))
	flush(t, c)

	// Assert
	if m.sentCount() != 2 || m.droppedCount(OutcomeError, DropRefused) != 1 {
		t.Fatalf("sent = %d, dropped = %v; want 2 sent and the poison event refused", m.sentCount(), m.dropped)
	}
}
