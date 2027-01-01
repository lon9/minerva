package audit_test

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/services/audit"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// These tests run the pkg/auditlog client against the real audit-writer ingest
// handler (services/audit), so a change to either side's wire contract (field mapping,
// ULID and source_service rules, per-event answers) fails here. They live in
// services/audit's external test package because pkg/auditlog cannot import
// services/audit, even in its own tests (services/audit imports pkg/auditlog).

type memorySubmitter struct {
	mu     sync.Mutex
	stored []auditchrepo.Event
}

func (s *memorySubmitter) Submit(_ context.Context, events []auditchrepo.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stored = append(s.stored, events...)
	return nil
}

func (s *memorySubmitter) snapshot() []auditchrepo.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]auditchrepo.Event(nil), s.stored...)
}

type fixedClass string

func (c fixedClass) Resolve(context.Context, string) string { return string(c) }

type allowAll struct{}

func (allowAll) Allow(string, int) bool { return true }

func fastConfig(m auditlog.Metrics) auditlog.Config {
	return auditlog.Config{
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

func flush(t *testing.T, c *auditlog.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
}

// compatMetrics records what the client reports.
type compatMetrics struct {
	mu       sync.Mutex
	sent     int
	rejected map[auditlog.Outcome]int
}

func (m *compatMetrics) Sent(_ context.Context, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent += n
}

func (m *compatMetrics) Rejected(_ context.Context, outcome auditlog.Outcome, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rejected == nil {
		m.rejected = map[auditlog.Outcome]int{}
	}
	m.rejected[outcome] += n
}

func (*compatMetrics) Dropped(context.Context, auditlog.Outcome, string, int) {}

func (*compatMetrics) ObserveQueueLength(string, func() int) func() { return func() {} }

func (m *compatMetrics) sentCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sent
}

func (m *compatMetrics) rejectedCount(outcome auditlog.Outcome) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rejected[outcome]
}

func dialRealWriter(t *testing.T, store *memorySubmitter, m auditlog.Metrics) *auditlog.Client {
	t.Helper()
	return dialRealWriterAs(t, store, m, "")
}

// dialRealWriterAs is dialRealWriter with the client's source_service replaced
// (empty keeps fastConfig's).
func dialRealWriterAs(t *testing.T, store *memorySubmitter, m auditlog.Metrics, source string) *auditlog.Client {
	t.Helper()
	srv := audit.NewIngestServer(audit.IngestDeps{
		Submitter: store,
		Retention: fixedClass("90d"),
		Limiter:   allowAll{},
	})
	lis := bufconn.Listen(1 << 20)
	gs := grpc.NewServer()
	auditv1.RegisterAuditIngestServiceServer(gs, srv)
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)

	cfg := fastConfig(m)
	if source != "" {
		cfg.SourceService = source
	}
	c, err := auditlog.Dial("passthrough:///bufnet", cfg, grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return lis.DialContext(ctx)
	}))
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = c.Shutdown(ctx)
	})
	return c
}

func validEvent() auditlog.Event {
	return auditlog.Event{
		ProjectID:    "proj-1",
		ActorType:    auditlog.ActorUser,
		ActorID:      "user-1",
		Action:       "iam.rolebindings.create",
		ResourceType: "role_binding",
		ResourceID:   "rb-1",
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     `{"role":"viewer"}`,
	}
}

func TestClientEventsAreAcceptedAndStoredByTheRealWriter(t *testing.T) {
	// Arrange
	store := &memorySubmitter{}
	m := &compatMetrics{}
	c := dialRealWriter(t, store, m)

	// Act
	c.Record(context.Background(), validEvent())
	denied := validEvent()
	denied.Outcome = auditlog.OutcomeDenied
	denied.ActorType = auditlog.ActorOperator
	c.Record(context.Background(), denied)
	flush(t, c)

	// Assert
	stored := store.snapshot()
	if len(stored) != 2 || m.sentCount() != 2 {
		t.Fatalf("stored %d events, sent = %d; want 2 and 2", len(stored), m.sentCount())
	}
	first, second := stored[0], stored[1]
	if first.SourceService != "iam-admin" || first.ProjectID != "proj-1" || first.Outcome != "success" || first.ActorType != "user" {
		t.Errorf("stored %+v, lost or mangled fields", first)
	}
	if second.Outcome != "denied" || second.ActorType != "operator" {
		t.Errorf("stored %+v, want a denied operator event", second)
	}
	// recorded_at is left to ClickHouse's column default, so the handler hands the
	// store a zero value; the point is that nothing the client sent leaks into it.
	if first.RetentionClass != "90d" || !first.RecordedAt.IsZero() {
		t.Errorf("stored %+v, the writer must assign retention_class and leave recorded_at to ClickHouse", first)
	}
	if first.Metadata != `{"role":"viewer"}` {
		t.Errorf("metadata = %q", first.Metadata)
	}
}

func TestClientCountsEventsTheRealWriterRejectsAndStillSendsTheRest(t *testing.T) {
	// Arrange
	store := &memorySubmitter{}
	m := &compatMetrics{}
	c := dialRealWriter(t, store, m)
	tooOld := validEvent()
	tooOld.OccurredAt = time.Now().Add(-audit.PastWindow - time.Hour)
	tooOld.Outcome = auditlog.OutcomeDenied
	noAction := validEvent()
	noAction.Action = ""

	// Act
	c.Record(context.Background(), validEvent())
	c.Record(context.Background(), tooOld)
	c.Record(context.Background(), noAction)
	flush(t, c)

	// Assert
	if got := len(store.snapshot()); got != 1 {
		t.Fatalf("stored %d events, want only the valid one", got)
	}
	if m.sentCount() != 1 || m.rejectedCount(auditlog.OutcomeDenied) != 1 || m.rejectedCount(auditlog.OutcomeSuccess) != 1 {
		t.Fatalf("sent = %d, rejected(denied) = %d, rejected(success) = %d; want 1, 1, 1",
			m.sentCount(), m.rejectedCount(auditlog.OutcomeDenied), m.rejectedCount(auditlog.OutcomeSuccess))
	}
}

func TestValidSourceServiceAgreesWithTheRealWriter(t *testing.T) {
	// The writer refuses (and the client never resends) an event whose
	// source_service it does not accept, so auditlog.ValidSourceService must not call a
	// name valid that the writer refuses, nor the reverse.
	for _, name := range []string{
		"iam", "project-admin", "1st", "-iam", "IAM", "iam admin",
		"a123456789012345678901234567890123456789012345678901234567890123",
		"a12345678901234567890123456789012345678901234567890123456789012",
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			store := &memorySubmitter{}
			c := dialRealWriterAs(t, store, &compatMetrics{}, name)

			// Act
			c.Record(context.Background(), validEvent())
			flush(t, c)

			// Assert
			stored := len(store.snapshot()) == 1
			if stored != auditlog.ValidSourceService(name) {
				t.Errorf("real writer stored the event = %v, but auditlog.ValidSourceService(%q) = %v", stored, name, auditlog.ValidSourceService(name))
			}
		})
	}
}

// TestMaxMetadataBytesIsTheWritersLimit pins auditlog.MaxMetadataBytes to what the real
// writer enforces: an event whose metadata is exactly that long is stored, one
// byte more is refused.
func TestMaxMetadataBytesIsTheWritersLimit(t *testing.T) {
	// Arrange
	store := &memorySubmitter{}
	c := dialRealWriter(t, store, &compatMetrics{})
	atLimit := validEvent()
	atLimit.Metadata = paddedMetadata(auditlog.MaxMetadataBytes)
	overLimit := validEvent()
	overLimit.Metadata = paddedMetadata(auditlog.MaxMetadataBytes + 1)

	// Act
	c.Record(context.Background(), atLimit)
	c.Record(context.Background(), overLimit)
	flush(t, c)

	// Assert
	stored := store.snapshot()
	if len(stored) != 1 || len(stored[0].Metadata) != auditlog.MaxMetadataBytes {
		t.Fatalf("stored %d events, want only the one with %d bytes of metadata", len(stored), auditlog.MaxMetadataBytes)
	}
}

func TestClientIDMetadataIsStoredByTheRealWriter(t *testing.T) {
	// Arrange
	store := &memorySubmitter{}
	c := dialRealWriter(t, store, &compatMetrics{})
	e := validEvent()
	e.Metadata = auditlog.MetadataWithClientID(e.Metadata, "mcp-client")

	// Act
	c.Record(context.Background(), e)
	flush(t, c)

	// Assert
	stored := store.snapshot()
	if len(stored) != 1 {
		t.Fatalf("stored %d events, want 1", len(stored))
	}
	got := decodeMetadata(t, stored[0].Metadata)
	if got["client_id"] != "mcp-client" || got["role"] != "viewer" {
		t.Errorf("stored metadata = %v, want both the sender's field and the client_id", got)
	}
}

// paddedMetadata is valid metadata of exactly total bytes.
func paddedMetadata(total int) string {
	return `{"pad":"` + strings.Repeat("x", total-len(`{"pad":""}`)) + `"}`
}

func decodeMetadata(t *testing.T, metadata string) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(metadata), &got); err != nil {
		t.Fatalf("metadata %q is not a JSON object: %v", metadata, err)
	}
	return got
}
