package platformevents

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// stubIngestServer answers PublishEvents according to a scripted function, or
// with err if set.
type stubIngestServer struct {
	notificationv1.UnimplementedNotificationIngestServiceServer
	respond func(*notificationv1.PublishEventsRequest) *notificationv1.PublishEventsResponse
	err     error
}

func (s *stubIngestServer) PublishEvents(_ context.Context, req *notificationv1.PublishEventsRequest) (*notificationv1.PublishEventsResponse, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.respond(req), nil
}

func startStubWorker(t *testing.T, srv *stubIngestServer) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	grpcSrv := grpc.NewServer()
	notificationv1.RegisterNotificationIngestServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)
	return lis.Addr().String()
}

func TestGRPCTransportSendRoundTrips(t *testing.T) {
	addr := startStubWorker(t, &stubIngestServer{
		respond: func(req *notificationv1.PublishEventsRequest) *notificationv1.PublishEventsResponse {
			results := make([]*notificationv1.EventResult, len(req.Events))
			for i, e := range req.Events {
				results[i] = &notificationv1.EventResult{NotificationEventId: e.NotificationEventId, Status: notificationv1.EventStatus_EVENT_STATUS_ACCEPTED}
			}
			return &notificationv1.PublishEventsResponse{Results: results}
		},
	})
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer conn.Close()
	tr := &grpcTransport{conn: conn, client: notificationv1.NewNotificationIngestServiceClient(conn)}

	results, err := tr.Send(context.Background(), []Event{{ID: "a"}, {ID: "b"}})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if len(results) != 2 || !results[0].Accepted || !results[1].Accepted {
		t.Fatalf("results = %+v, want both accepted", results)
	}
}

func TestGRPCTransportSendClassifiesErrorCodes(t *testing.T) {
	cases := []struct {
		name       string
		code       codes.Code
		permanent  bool
		suspect    bool
		dropSingle bool
	}{
		{"invalid_argument_is_permanent", codes.InvalidArgument, true, false, false},
		{"unimplemented_is_permanent", codes.Unimplemented, true, false, false},
		{"internal_is_suspect_drop_single", codes.Internal, false, true, true},
		{"resource_exhausted_is_suspect_keep_retrying", codes.ResourceExhausted, false, true, false},
		{"unavailable_is_neither", codes.Unavailable, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			addr := startStubWorker(t, &stubIngestServer{err: status.Error(tc.code, "boom")})
			conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			defer conn.Close()
			tr := &grpcTransport{conn: conn, client: notificationv1.NewNotificationIngestServiceClient(conn)}

			_, err = tr.Send(context.Background(), []Event{{ID: "a"}})
			if err == nil {
				t.Fatal("send: want an error")
			}
			if got := isPermanent(err); got != tc.permanent {
				t.Errorf("isPermanent = %v, want %v", got, tc.permanent)
			}
			var s *suspectError
			isSuspect := errors.As(err, &s)
			if isSuspect != tc.suspect {
				t.Errorf("is suspectError = %v, want %v", isSuspect, tc.suspect)
			}
			if isSuspect && s.DropSingle != tc.dropSingle {
				t.Errorf("dropSingle = %v, want %v", s.DropSingle, tc.dropSingle)
			}
		})
	}
}

func TestGRPCTransportClose(t *testing.T) {
	addr := startStubWorker(t, &stubIngestServer{})
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	tr := &grpcTransport{conn: conn, client: notificationv1.NewNotificationIngestServiceClient(conn)}
	if err := tr.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}

func TestDialConnectsAndClientSendsThroughIt(t *testing.T) {
	addr := startStubWorker(t, &stubIngestServer{
		respond: func(req *notificationv1.PublishEventsRequest) *notificationv1.PublishEventsResponse {
			results := make([]*notificationv1.EventResult, len(req.Events))
			for i, e := range req.Events {
				results[i] = &notificationv1.EventResult{NotificationEventId: e.NotificationEventId, Status: notificationv1.EventStatus_EVENT_STATUS_ACCEPTED}
			}
			return &notificationv1.PublishEventsResponse{Results: results}
		},
	})
	c, err := Dial(addr, Config{SourceService: "project", FlushInterval: 5 * time.Millisecond})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	c.Record(context.Background(), Event{ID: "dialed"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := c.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func TestDialRequiresSourceService(t *testing.T) {
	if _, err := Dial("127.0.0.1:0", Config{}); err == nil {
		t.Fatal("Dial with no SourceService: want an error")
	}
}

func TestToProtoOmitsSourceServiceAndConvertsScope(t *testing.T) {
	occurred := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	e := Event{
		ID:          "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		EventType:   "project.created",
		Scope:       ScopeProject,
		ProjectID:   "00000000-0000-0000-0000-000000000001",
		PrincipalID: "",
		OccurredAt:  occurred,
		Payload:     `{"name":"demo"}`,
	}
	got := toProto(e)

	if got.NotificationEventId != e.ID || got.EventType != e.EventType || got.ProjectId != e.ProjectID || got.Payload != e.Payload {
		t.Fatalf("toProto = %+v, fields do not match Event", got)
	}
	if got.Scope != notificationv1.Scope_SCOPE_PROJECT {
		t.Fatalf("Scope = %v, want SCOPE_PROJECT", got.Scope)
	}
	if !got.OccurTime.AsTime().Equal(occurred) {
		t.Fatalf("OccurredAt = %v, want %v", got.OccurTime.AsTime(), occurred)
	}
}

func TestScopeToProtoUnknownMapsToUnspecified(t *testing.T) {
	if got := scopeToProto(Scope("bogus")); got != notificationv1.Scope_SCOPE_UNSPECIFIED {
		t.Fatalf("scopeToProto(bogus) = %v, want SCOPE_UNSPECIFIED", got)
	}
}

func TestScopeToProtoEveryKnownScope(t *testing.T) {
	cases := map[Scope]notificationv1.Scope{
		ScopePrincipal: notificationv1.Scope_SCOPE_PRINCIPAL,
		ScopeProject:   notificationv1.Scope_SCOPE_PROJECT,
		ScopeGlobal:    notificationv1.Scope_SCOPE_GLOBAL,
		ScopeOperator:  notificationv1.Scope_SCOPE_OPERATOR,
	}
	for in, want := range cases {
		if got := scopeToProto(in); got != want {
			t.Errorf("scopeToProto(%s) = %v, want %v", in, got, want)
		}
	}
}

func TestSeverityToProtoUnknownMapsToUnspecified(t *testing.T) {
	if got := severityToProto(Severity("bogus")); got != notificationv1.Severity_SEVERITY_UNSPECIFIED {
		t.Fatalf("severityToProto(bogus) = %v, want SEVERITY_UNSPECIFIED", got)
	}
}

func TestSeverityToProtoEveryKnownSeverity(t *testing.T) {
	cases := map[Severity]notificationv1.Severity{
		SeverityInfo:    notificationv1.Severity_SEVERITY_INFO,
		SeverityWarning: notificationv1.Severity_SEVERITY_WARNING,
		SeverityError:   notificationv1.Severity_SEVERITY_ERROR,
	}
	for in, want := range cases {
		if got := severityToProto(in); got != want {
			t.Errorf("severityToProto(%s) = %v, want %v", in, got, want)
		}
	}
}

func TestToProtoConvertsSeverity(t *testing.T) {
	got := toProto(Event{ID: "a", Severity: SeverityWarning})
	if got.Severity != notificationv1.Severity_SEVERITY_WARNING {
		t.Fatalf("Severity = %v, want SEVERITY_WARNING", got.Severity)
	}
}
