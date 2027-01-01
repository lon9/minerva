package audit

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	auditdbtest "github.com/lon9/minerva/db/audit/dbtest"
	"github.com/lon9/minerva/db/auditch"
	chdbtest "github.com/lon9/minerva/db/auditch/dbtest"
	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// These tests run the writer's real stack, IngestServer -> Batcher ->
// EventRepository, against a migrated ClickHouse and Postgres started with
// testcontainers (they need Docker, like the db/... tier). The ClickHouse
// connection is the least-privilege runtime user, as in production.

type stack struct {
	repo     *auditchrepo.EventRepository
	policies *auditrepo.RetentionPolicyRepository
	conn     driver.Conn
	prune    driver.Conn
	pool     *pgxpool.Pool
}

// newStack starts ClickHouse and Postgres, applies the embedded migrations exactly
// as `audit-admin migrate` does, and returns the runtime-user repositories. The
// containers live as long as t, so it is called once by the parent test and the
// scenarios run as its subtests, isolated from each other by project id.
func newStack(t *testing.T) *stack {
	t.Helper()
	srv := chdbtest.NewClickHouse(t)
	pool := auditdbtest.NewPostgres(t)
	migrate := srv.Conn(t, chdbtest.MigrateUser, chdbtest.MigratePassword)
	if err := auditch.Apply(context.Background(), migrate, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	return &stack{
		repo:     auditchrepo.NewEventRepository(runtime),
		policies: auditrepo.NewRetentionPolicyRepository(pool),
		conn:     runtime,
		prune:    srv.Conn(t, chdbtest.PruneUser, chdbtest.PrunePassword),
		pool:     pool,
	}
}

// TestIngestAgainstRealStores runs every scenario against one ClickHouse and one
// Postgres.
func TestIngestAgainstRealStores(t *testing.T) {
	s := newStack(t)
	scenarios := map[string]func(*testing.T, *stack){
		"stores events with the project retention class":      testIngestStoresEventsWithTheProjectsRetentionClass,
		"default class without a policy":                      testIngestUsesTheDefaultClassForAProjectWithoutAPolicy,
		"records when the policy store is down":               testIngestRecordsWhenThePolicyStoreIsDown,
		"retry after a lost ack lands once":                   testIngestRetryAfterALostAckLandsOnce,
		"resend in a different batch is invisible to reads":   testIngestResendInADifferentBatchIsInvisibleToReads,
		"rejects an event outside the window without storing": testIngestRejectsAnEventDatedOutsideTheWindowWithoutStoringIt,
		"many concurrent requests all commit":                 testIngestManyConcurrentRequestsAllCommit,
	}
	for name, run := range scenarios {
		t.Run(name, func(t *testing.T) { run(t, s) })
	}
}

// flakyStore fails its first n inserts *after* the rows were written, the
// worst case for a retry: ClickHouse committed but the ack never arrived.
type flakyStore struct {
	inner    EventStore
	mu       sync.Mutex
	failures int
	calls    int
}

func (f *flakyStore) BatchInsert(ctx context.Context, events []auditchrepo.Event, token string) error {
	if err := f.inner.BatchInsert(ctx, events, token); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.calls <= f.failures {
		return errors.New("connection reset after commit")
	}
	return nil
}

func integrationServer(store EventStore, policies PolicyReader, resolverCfg RetentionConfig) (*IngestServer, *Batcher) {
	batcher := NewBatcher(store, nil, BatcherConfig{
		MaxWait: 10 * time.Millisecond, InitialBackoff: time.Millisecond, MaxBackoff: 5 * time.Millisecond,
	})
	srv := NewIngestServer(IngestDeps{
		Submitter: batcher,
		Retention: NewRetentionResolver(policies, nil, resolverCfg),
		Limiter:   NewRateLimiter(RateLimitConfig{}),
		Now:       time.Now,
	})
	return srv, batcher
}

// liveEvent is a valid event dated now, so it passes the real clock's window.
func liveEvent(id, projectID string) *auditv1.AuditEvent {
	e := validEvent()
	e.AuditEventId, e.ProjectId = id, projectID
	e.OccurTime = timestamppb.New(time.Now().Add(-time.Second).Truncate(time.Millisecond))
	return e
}

func listAll(t *testing.T, s *stack, projectID string) []auditchrepo.Event {
	t.Helper()
	page, err := s.repo.List(context.Background(), auditchrepo.ListFilter{ProjectID: projectID, PageSize: 100})
	if err != nil {
		t.Fatalf("List(%s): %v", projectID, err)
	}
	return page.Events
}

func testIngestStoresEventsWithTheProjectsRetentionClass(t *testing.T, s *stack) {
	// Arrange
	const project = "it-retention"
	if _, err := upsertPolicy(context.Background(), s.policies, auditrepo.RetentionPolicy{ProjectID: project, RetentionClass: "365d"}); err != nil {
		t.Fatalf("Upsert policy: %v", err)
	}
	srv, batcher := integrationServer(s.repo, s.policies, RetentionConfig{})
	defer batcher.Close(context.Background())

	// Act
	resp, err := srv.RecordEvents(connecttest.WithRequest(t, context.Background(), &auditv1.RecordEventsRequest{
		Events: []*auditv1.AuditEvent{liveEvent(ulid(1), project), liveEvent(ulid(2), project)},
	}))

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents() = %v", err)
	}
	for i, st := range statuses(resp) {
		if st != auditv1.EventStatus_EVENT_STATUS_ACCEPTED {
			t.Errorf("result %d = %v, want ACCEPTED", i, st)
		}
	}
	got := listAll(t, s, project)
	if len(got) != 2 {
		t.Fatalf("stored %d events, want 2", len(got))
	}
	for _, e := range got {
		if e.RetentionClass != "365d" {
			t.Errorf("event %s retention_class = %q, want %q", e.ID, e.RetentionClass, "365d")
		}
		if e.RecordedAt.IsZero() {
			t.Errorf("event %s has no recorded_at: ClickHouse should have assigned it", e.ID)
		}
	}
}

func testIngestUsesTheDefaultClassForAProjectWithoutAPolicy(t *testing.T, s *stack) {
	// Arrange
	const project = "it-no-policy"
	srv, batcher := integrationServer(s.repo, s.policies, RetentionConfig{})
	defer batcher.Close(context.Background())

	// Act
	_, err := srv.RecordEvents(connecttest.WithRequest(t, context.Background(), &auditv1.RecordEventsRequest{Events: []*auditv1.AuditEvent{liveEvent(ulid(3), project)}}))

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents() = %v", err)
	}
	if got := listAll(t, s, project); len(got) != 1 || got[0].RetentionClass != auditrepo.DefaultRetentionClass {
		t.Errorf("stored = %+v, want one event in class %q", got, auditrepo.DefaultRetentionClass)
	}
}

// audit-log-design.md 4.2節 with the real stores: a dead policy store must not
// stop recording.
func testIngestRecordsWhenThePolicyStoreIsDown(t *testing.T, s *stack) {
	// Arrange
	const project = "it-policy-down"
	srv, batcher := integrationServer(s.repo, &fakePolicyReader{err: errors.New("postgres down")}, RetentionConfig{})
	defer batcher.Close(context.Background())

	// Act
	_, err := srv.RecordEvents(connecttest.WithRequest(t, context.Background(), &auditv1.RecordEventsRequest{Events: []*auditv1.AuditEvent{liveEvent(ulid(4), project)}}))

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents() = %v", err)
	}
	if got := listAll(t, s, project); len(got) != 1 || got[0].RetentionClass != "90d" {
		t.Errorf("stored = %+v, want one event in the default class 90d", got)
	}
}

// ADR-0044 冪等性(a): the insert succeeded but the ack was lost, so the batcher
// retries the identical batch under the same token and ClickHouse drops it.
func testIngestRetryAfterALostAckLandsOnce(t *testing.T, s *stack) {
	// Arrange
	const project = "it-lost-ack"
	flaky := &flakyStore{inner: s.repo, failures: 2}
	srv, batcher := integrationServer(flaky, s.policies, RetentionConfig{})
	defer batcher.Close(context.Background())

	// Act
	_, err := srv.RecordEvents(connecttest.WithRequest(t, context.Background(), &auditv1.RecordEventsRequest{
		Events: []*auditv1.AuditEvent{liveEvent(ulid(5), project), liveEvent(ulid(6), project)},
	}))

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents() = %v, want success after the retries", err)
	}
	if flaky.calls != 3 {
		t.Errorf("insert attempts = %d, want 3", flaky.calls)
	}
	physical := countRows(t, s, project)
	if physical != 2 {
		t.Errorf("physical rows = %d, want 2: the same token must make the retries no-ops", physical)
	}
}

// ADR-0044 冪等性(b)(c): a sender resends after a writer died; the events reach
// another writer in a different batch, so the token differs and the insert is
// not deduplicated. Reads must still show each event once.
func testIngestResendInADifferentBatchIsInvisibleToReads(t *testing.T, s *stack) {
	// Arrange
	const project = "it-resend"
	srv, batcher := integrationServer(s.repo, s.policies, RetentionConfig{})
	defer batcher.Close(context.Background())
	a, b, c := liveEvent(ulid(7), project), liveEvent(ulid(8), project), liveEvent(ulid(9), project)

	// Act: first delivery {a,b}; the resend arrives regrouped as {b,c}.
	if _, err := srv.RecordEvents(connecttest.WithRequest(t, context.Background(), &auditv1.RecordEventsRequest{Events: []*auditv1.AuditEvent{a, b}})); err != nil {
		t.Fatalf("first RecordEvents() = %v", err)
	}
	if _, err := srv.RecordEvents(connecttest.WithRequest(t, context.Background(), &auditv1.RecordEventsRequest{Events: []*auditv1.AuditEvent{b, c}})); err != nil {
		t.Fatalf("resend RecordEvents() = %v", err)
	}

	// Assert
	if got := listAll(t, s, project); len(got) != 3 {
		t.Errorf("List returned %d events, want 3 (a, b, c each once)", len(got))
	}
}

func testIngestRejectsAnEventDatedOutsideTheWindowWithoutStoringIt(t *testing.T, s *stack) {
	// Arrange
	const project = "it-window"
	srv, batcher := integrationServer(s.repo, s.policies, RetentionConfig{})
	defer batcher.Close(context.Background())
	stale := liveEvent(ulid(10), project)
	stale.OccurTime = timestamppb.New(time.Now().AddDate(0, -2, 0))

	// Act
	resp, err := srv.RecordEvents(connecttest.WithRequest(t, context.Background(), &auditv1.RecordEventsRequest{Events: []*auditv1.AuditEvent{stale, liveEvent(ulid(11), project)}}))

	// Assert
	if err != nil {
		t.Fatalf("RecordEvents() = %v", err)
	}
	if got := statuses(resp); got[0] != auditv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION || got[1] != auditv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Errorf("statuses = %v, want [REJECTED_VALIDATION ACCEPTED]", got)
	}
	if n := countRows(t, s, project); n != 1 {
		t.Errorf("physical rows = %d, want 1: the stale event must not reach ClickHouse", n)
	}
}

func testIngestManyConcurrentRequestsAllCommit(t *testing.T, s *stack) {
	// Arrange
	const project = "it-concurrent"
	srv, batcher := integrationServer(s.repo, s.policies, RetentionConfig{})
	defer batcher.Close(context.Background())

	// Act
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			_, err := srv.RecordEvents(connecttest.WithRequest(t, context.Background(), &auditv1.RecordEventsRequest{
				Events: []*auditv1.AuditEvent{liveEvent(ulid(100+i*2), project), liveEvent(ulid(101+i*2), project)},
			}))
			if err != nil {
				t.Errorf("request %d: %v", i, err)
			}
		})
	}
	wg.Wait()

	// Assert
	if n := countRows(t, s, project); n != 40 {
		t.Errorf("physical rows = %d, want 40", n)
	}
}

func countRows(t *testing.T, s *stack, projectID string) int {
	t.Helper()
	var n uint64
	row := s.conn.QueryRow(context.Background(), "SELECT count() FROM audit.audit_events WHERE project_id = ?", projectID)
	if err := row.Scan(&n); err != nil {
		t.Fatalf("count rows for %s: %v", projectID, err)
	}
	return int(n)
}

// upsertPolicy stores p over whatever the project currently has.
func upsertPolicy(ctx context.Context, policies *auditrepo.RetentionPolicyRepository, p auditrepo.RetentionPolicy) (auditrepo.RetentionPolicy, error) {
	current, err := policies.Get(ctx, p.ProjectID)
	if err != nil {
		return auditrepo.RetentionPolicy{}, err
	}
	return policies.Upsert(ctx, p, current)
}
