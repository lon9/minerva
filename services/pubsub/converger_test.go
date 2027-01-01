package pubsub_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/pubsub/dbtest"
	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/natsaccount"
	"github.com/lon9/minerva/services/pubsub"
)

var testLimits = natsaccount.AccountLimits{
	MaxConnections: 10, MaxPayloadBytes: 1 << 20, MaxStreams: 10, MaxConsumers: 10,
}

// recordingBackend wraps a Backend to count calls, capture the last pushed
// Account JWT and inject failures.
type recordingBackend struct {
	pubsub.Backend

	mu           sync.Mutex
	pushedJWT    string
	ensureStream atomic.Int32
	failWith     error
}

func (r *recordingBackend) setFailure(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failWith = err
}

func (r *recordingBackend) failure() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failWith
}

func (r *recordingBackend) PushAccountJWT(ctx context.Context, key, token string) error {
	if err := r.failure(); err != nil {
		return err
	}
	r.mu.Lock()
	r.pushedJWT = token
	r.mu.Unlock()
	return r.Backend.PushAccountJWT(ctx, key, token)
}

func (r *recordingBackend) EnsureStream(ctx context.Context, acct pubsub.AccountRef, spec pubsub.StreamSpec) (bool, error) {
	r.ensureStream.Add(1)
	if err := r.failure(); err != nil {
		return false, err
	}
	return r.Backend.EnsureStream(ctx, acct, spec)
}

func (r *recordingBackend) lastJWT() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pushedJWT
}

type convergerFixture struct {
	t           testing.TB
	nats        *tenantNATS
	backend     *recordingBackend
	pool        *pgxpool.Pool
	accounts    *pubsubrepo.AccountRepository
	topics      *pubsubrepo.TopicRepository
	subs        *pubsubrepo.SubscriptionRepository
	revocations *pubsubrepo.RevocationRepository
	conv        *pubsub.Converger
}

func newConvergerFixture(t testing.TB) *convergerFixture {
	t.Helper()
	n := startTenantNATS(t)
	real := n.backend(1)
	t.Cleanup(real.Close)
	pool := dbtest.NewPostgres(t)
	f := &convergerFixture{
		t:           t,
		nats:        n,
		backend:     &recordingBackend{Backend: real},
		pool:        pool,
		accounts:    pubsubrepo.NewAccountRepository(pool),
		topics:      pubsubrepo.NewTopicRepository(pool),
		subs:        pubsubrepo.NewSubscriptionRepository(pool),
		revocations: pubsubrepo.NewRevocationRepository(pool),
	}
	f.conv = f.newConverger()
	return f
}

func (f *convergerFixture) newConverger() *pubsub.Converger {
	return f.newConvergerWith(f.backend, 0)
}

func (f *convergerFixture) newConvergerWith(backend pubsub.Backend, concurrency int) *pubsub.Converger {
	return pubsub.NewConverger(pubsub.ConvergerConfig{
		Concurrency:   concurrency,
		Accounts:      f.accounts,
		Topics:        f.topics,
		Subscriptions: f.subs,
		Revocations:   f.revocations,
		Backend:       backend,
		Signer:        f.nats.signer,
		Limits:        pubsub.StaticLimits(testLimits),
		Resync:        time.Hour,
	})
}

func (f *convergerFixture) account(project string) pubsubrepo.Account {
	f.t.Helper()
	keys, err := f.nats.signer.NewAccountKeys(context.Background())
	require.NoError(f.t, err)
	a, err := f.accounts.Ensure(context.Background(), pubsubrepo.NewAccount{
		ProjectID: project, AccountPublicKey: keys.AccountPublicKey, SigningKeyRef: keys.SigningKeyRef,
	})
	require.NoError(f.t, err)
	return a
}

func (f *convergerFixture) topic(project, name string) pubsubrepo.Topic {
	f.t.Helper()
	topic, err := f.topics.Create(context.Background(), pubsubrepo.NewTopic{
		ProjectID: project, Name: name, RetentionSeconds: 86400, MaxBytes: 1 << 20, MaxMsgBytes: 1 << 10,
	})
	require.NoError(f.t, err)
	return topic
}

func (f *convergerFixture) subscription(project, topicID, name string) pubsubrepo.Subscription {
	f.t.Helper()
	sub, err := f.subs.Create(context.Background(), pubsubrepo.NewSubscription{
		ProjectID: project, TopicID: topicID, Name: name, AckWaitSeconds: 30, MaxDeliver: 5, StartFrom: "ALL",
	})
	require.NoError(f.t, err)
	return sub
}

func (f *convergerFixture) run() pubsub.RunStats {
	f.t.Helper()
	stats, err := f.conv.RunOnce(context.Background())
	require.NoError(f.t, err)
	return stats
}

func (f *convergerFixture) js(a pubsubrepo.Account) jetstream.JetStream {
	return jetstreamOf(f.t, f.nats, pubsub.AccountRef{PublicKey: a.AccountPublicKey, SigningKeyRef: a.SigningKeyRef})
}

func (f *convergerFixture) makeDue(table, id string) {
	f.t.Helper()
	_, err := f.pool.Exec(context.Background(), fmt.Sprintf(`UPDATE %s SET next_attempt_at = now() WHERE id = $1`, table), id)
	require.NoError(f.t, err)
}

func TestConverger_PushesPendingAccountAndActivatesIt(t *testing.T) {
	f := newConvergerFixture(t)
	project := uuid.New().String()
	acct := f.account(project)

	stats := f.run()

	got, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", got.State)
	require.Equal(t, 1, stats.Handled)
	claims, err := jwt.DecodeAccountClaims(f.backend.lastJWT())
	require.NoError(t, err)
	require.Equal(t, acct.AccountPublicKey, claims.Subject)
	require.Equal(t, testLimits.MaxStreams, claims.Limits.Streams)
	signingPub, err := f.nats.signer.SigningPublicKey(context.Background(), acct.SigningKeyRef)
	require.NoError(t, err)
	require.True(t, claims.SigningKeys.Contains(signingPub))
}

func TestConverger_RecordsTheOperatorKeyThatSignedThePush(t *testing.T) {
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)

	f.run()

	got, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)
	require.Equal(t, f.nats.signer.OperatorPublicKey(), got.SignedBy)
}

func TestConverger_ResignsActiveAccountsWithTheRotatedOperatorKey(t *testing.T) {
	f := newConvergerFixture(t)
	project := uuid.New().String()
	acct := f.account(project)
	f.run()
	f.conv = pubsub.NewConverger(pubsub.ConvergerConfig{
		Accounts: f.accounts, Topics: f.topics, Subscriptions: f.subs, Revocations: f.revocations,
		Backend: f.backend, Signer: f.nats.rotated, Limits: pubsub.StaticLimits(testLimits), Resync: time.Hour,
	})
	_, err := f.pool.Exec(context.Background(), `UPDATE pubsub_accounts SET next_attempt_at = now() WHERE project_id = $1`, project)
	require.NoError(t, err)

	f.run()

	got, err := f.accounts.Get(context.Background(), project)
	require.NoError(t, err)
	require.Equal(t, f.nats.rotated.OperatorPublicKey(), got.SignedBy)
	claims, err := jwt.DecodeAccountClaims(f.backend.lastJWT())
	require.NoError(t, err)
	require.Equal(t, f.nats.rotated.OperatorPublicKey(), claims.Issuer, "the pushed JWT is signed by the new key")
	require.Equal(t, acct.AccountPublicKey, claims.Subject)
	n, err := f.accounts.CountNotSignedBy(context.Background(), f.nats.rotated.OperatorPublicKey())
	require.NoError(t, err)
	require.Zero(t, n)
}

func TestConverger_CreatesStreamForPendingTopic(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	acct := f.account(project)
	topic := f.topic(project, "orders")

	f.run()

	got, err := f.topics.Get(ctx, project, topic.ID)
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", got.State)
	stream, err := f.js(acct).Stream(ctx, "orders")
	require.NoError(t, err)
	require.Equal(t, int64(1<<20), stream.CachedInfo().Config.MaxBytes)
}

func TestConverger_CreatesConsumerForPendingSubscription(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	acct := f.account(project)
	topic := f.topic(project, "orders")
	f.run()
	sub := f.subscription(project, topic.ID, "billing")

	f.run()

	got, err := f.subs.Get(ctx, project, sub.ID)
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", got.State)
	consumer, err := f.js(acct).Consumer(ctx, "orders", "billing")
	require.NoError(t, err)
	require.Equal(t, 5, consumer.CachedInfo().Config.MaxDeliver)
}

func TestConverger_DeletesStreamAndConsumersOfDeletedTopic(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	acct := f.account(project)
	topic := f.topic(project, "orders")
	f.run()
	sub := f.subscription(project, topic.ID, "billing")
	f.run()
	require.NoError(t, f.topics.MarkDeleting(ctx, project, topic.ID))

	f.run()

	_, err := f.js(acct).Stream(ctx, "orders")
	require.ErrorIs(t, err, jetstream.ErrStreamNotFound)
	_, topicErr := f.topics.Get(ctx, project, topic.ID)
	_, subErr := f.subs.Get(ctx, project, sub.ID)
	require.ErrorIs(t, topicErr, pubsubrepo.ErrNotFound)
	require.ErrorIs(t, subErr, pubsubrepo.ErrNotFound)
}

func TestConverger_DeletesOnlyTheConsumerOfADeletedSubscription(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	acct := f.account(project)
	topic := f.topic(project, "orders")
	f.run()
	billing := f.subscription(project, topic.ID, "billing")
	f.subscription(project, topic.ID, "audit")
	f.run()
	require.NoError(t, f.subs.MarkDeleting(ctx, project, billing.ID))

	f.run()

	js := f.js(acct)
	_, billingErr := js.Consumer(ctx, "orders", "billing")
	_, auditErr := js.Consumer(ctx, "orders", "audit")
	require.ErrorIs(t, billingErr, jetstream.ErrConsumerNotFound)
	require.NoError(t, auditErr)
}

func TestConverger_RepairsAStreamLostBehindItsBack(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	acct := f.account(project)
	topic := f.topic(project, "orders")
	f.run()
	require.NoError(t, f.js(acct).DeleteStream(ctx, "orders"))
	f.makeDue("pubsub_topics", topic.ID) // the periodic re-verification comes due

	f.run()

	_, err := f.js(acct).Stream(ctx, "orders")
	require.NoError(t, err)
}

func TestConverger_DoesNotTouchActiveTopicBeforeResyncIsDue(t *testing.T) {
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	f.topic(project, "orders")
	f.run()
	calls := f.backend.ensureStream.Load()

	stats := f.run()

	require.Equal(t, 0, stats.Handled)
	require.Equal(t, calls, f.backend.ensureStream.Load())
}

func TestConverger_RecordsFailureAndBacksOff(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	topic := f.topic(project, "orders")
	f.run()
	f.backend.setFailure(errors.New("nats unreachable"))
	other := f.topic(project, "events")

	stats := f.run()
	again := f.run()

	got, err := f.topics.Get(ctx, project, other.ID)
	require.NoError(t, err)
	require.Equal(t, "PENDING", got.State)
	require.Contains(t, got.FailureReason, "nats unreachable")
	require.Equal(t, 1, got.FailureCount)
	require.Equal(t, 1, stats.Failed)
	require.Equal(t, 0, again.Handled, "a failing row waits out its backoff")
	still, err := f.topics.Get(ctx, project, topic.ID)
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", still.State)
}

func TestConverger_RecoversOnceTheBackendRecovers(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	f.run()
	f.backend.setFailure(errors.New("nats unreachable"))
	topic := f.topic(project, "orders")
	f.run()
	f.backend.setFailure(nil)
	f.makeDue("pubsub_topics", topic.ID)

	f.run()

	got, err := f.topics.Get(ctx, project, topic.ID)
	require.NoError(t, err)
	require.Equal(t, "ACTIVE", got.State)
	require.Empty(t, got.FailureReason)
}

func TestConverger_TopicWaitsWhileItsAccountIsNotActive(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	f.backend.setFailure(errors.New("resolver down"))
	topic := f.topic(project, "orders")

	f.run()

	got, err := f.topics.Get(ctx, project, topic.ID)
	require.NoError(t, err)
	require.Equal(t, "PENDING", got.State)
	require.NotEmpty(t, got.FailureReason)
	acct, err := f.accounts.Get(ctx, project)
	require.NoError(t, err)
	require.Equal(t, "PENDING", acct.State)
	require.NotEmpty(t, acct.FailureReason)
}

func TestConverger_PushesRevocationsIntoTheAccountJWT(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	f.run()
	revoked, err := nkeys.CreateUser()
	require.NoError(t, err)
	revokedPub, _ := revoked.PublicKey()
	require.NoError(t, f.revocations.Add(ctx, project, revokedPub))
	_, err = f.accounts.BumpJWTVersion(ctx, project)
	require.NoError(t, err)

	f.run()

	claims, err := jwt.DecodeAccountClaims(f.backend.lastJWT())
	require.NoError(t, err)
	require.Contains(t, claims.Revocations, revokedPub)
}

func TestConverger_ReplicasNeverApplyTheSameTopicTwice(t *testing.T) {
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	f.run() // the Account is ACTIVE before any Topic exists
	for i := range 12 {
		f.topic(project, fmt.Sprintf("topic-%d", i))
	}
	before := f.backend.ensureStream.Load()

	var wg sync.WaitGroup
	for range 3 {
		replica := f.newConverger()
		wg.Go(func() {
			_, err := replica.RunOnce(context.Background())
			require.NoError(t, err)
		})
	}
	wg.Wait()

	require.Equal(t, int32(12), f.backend.ensureStream.Load()-before)
}

func TestConverger_RunConvergesInTheBackgroundUntilCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	topic := f.topic(project, "orders")
	done := make(chan struct{})

	go func() { f.conv.Run(ctx); close(done) }()

	require.Eventually(t, func() bool {
		got, err := f.topics.Get(context.Background(), project, topic.ID)
		return err == nil && got.State == "ACTIVE"
	}, 15*time.Second, 50*time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context was cancelled")
	}
}

func TestConverger_TopicWithoutAnAccountFailsButItsDeletionCompletes(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	orphan := f.topic(project, "orders")

	f.run()
	failed, err := f.topics.Get(ctx, project, orphan.ID)
	require.NoError(t, err)
	require.NoError(t, f.topics.MarkDeleting(ctx, project, orphan.ID))
	f.makeDue("pubsub_topics", orphan.ID)
	f.run()

	require.Contains(t, failed.FailureReason, "no NATS account")
	_, err = f.topics.Get(ctx, project, orphan.ID)
	require.ErrorIs(t, err, pubsubrepo.ErrNotFound, "with no Account there is no Stream left to delete")
}

func TestConverger_SubscriptionOfAGoneTopicFailsButItsDeletionCompletes(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	topic := f.topic(project, "orders")
	f.run()
	sub := f.subscription(project, topic.ID, "billing")
	_, err := f.pool.Exec(ctx, `UPDATE pubsub_topics SET state = 'DELETED' WHERE id = $1`, topic.ID)
	require.NoError(t, err)

	f.run()
	failed, err := f.subs.Get(ctx, project, sub.ID)
	require.NoError(t, err)
	require.NoError(t, f.subs.MarkDeleting(ctx, project, sub.ID))
	f.makeDue("pubsub_subscriptions", sub.ID)
	f.run()

	require.Contains(t, failed.FailureReason, "topic does not exist")
	_, err = f.subs.Get(ctx, project, sub.ID)
	require.ErrorIs(t, err, pubsubrepo.ErrNotFound)
}

func TestConverger_LeavesAnAccountBeingDeletedAlone(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	_, err := f.pool.Exec(ctx, `UPDATE pubsub_accounts SET state = 'DELETING' WHERE project_id = $1`, project)
	require.NoError(t, err)

	stats := f.run()

	require.Equal(t, 0, stats.Failed)
	require.Empty(t, f.backend.lastJWT(), "a DELETING Account must not be pushed back into the cluster")
}

func TestConverger_BoundsTheStoredFailureReason(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	f.run()
	f.backend.setFailure(errors.New(strings.Repeat("x", 5000)))
	topic := f.topic(project, "orders")

	f.run()

	got, err := f.topics.Get(ctx, project, topic.ID)
	require.NoError(t, err)
	require.LessOrEqual(t, len(got.FailureReason), 500)
}

func TestConverger_PushesAZeroConnectionJWTWhileTheAccountIsSuspended(t *testing.T) {
	ctx := context.Background()
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	f.run()
	_, err := f.accounts.Suspend(ctx, project, "abuse")
	require.NoError(t, err)

	f.run()

	suspended, err := jwt.DecodeAccountClaims(f.backend.lastJWT())
	require.NoError(t, err)
	require.Equal(t, int64(0), suspended.Limits.Conn)

	_, err = f.accounts.Resume(ctx, project)
	require.NoError(t, err)
	f.run()

	resumed, err := jwt.DecodeAccountClaims(f.backend.lastJWT())
	require.NoError(t, err)
	require.Equal(t, int64(testLimits.MaxConnections), resumed.Limits.Conn)
}

type convergenceRecord struct {
	kind   string
	result string
}

type fakeMetrics struct {
	mu      sync.Mutex
	records []convergenceRecord
	drifts  []string
}

func (m *fakeMetrics) Drift(_ context.Context, kind string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.drifts = append(m.drifts, kind)
}

func (m *fakeMetrics) allDrifts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.drifts...)
}

func (m *fakeMetrics) Convergence(_ context.Context, kind, result string, _ time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records = append(m.records, convergenceRecord{kind, result})
}

func (m *fakeMetrics) all() []convergenceRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]convergenceRecord(nil), m.records...)
}

func TestConverger_ReportsOneResultPerConvergedRow(t *testing.T) {
	f := newConvergerFixture(t)
	metrics := &fakeMetrics{}
	f.conv = pubsub.NewConverger(pubsub.ConvergerConfig{
		Accounts: f.accounts, Topics: f.topics, Subscriptions: f.subs, Revocations: f.revocations,
		Backend: f.backend, Signer: f.nats.signer, Limits: pubsub.StaticLimits(testLimits),
		Resync: time.Hour, Metrics: metrics,
	})
	project := uuid.New().String()
	f.account(project)
	topic := f.topic(project, "orders")

	f.run()
	f.subscription(project, topic.ID, "billing")
	f.run()
	f.backend.setFailure(errors.New("nats unreachable"))
	f.topic(project, "events")
	f.run()

	require.Equal(t, []convergenceRecord{
		{"account", "success"},
		{"topic", "success"},
		{"subscription", "success"},
		{"topic", "failure"},
	}, metrics.all())
}

func TestConverger_ReportsDriftOnlyWhenAnActiveRowHadToBeRepaired(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newConvergerFixture(t)
	metrics := &fakeMetrics{}
	f.conv = pubsub.NewConverger(pubsub.ConvergerConfig{
		Accounts: f.accounts, Topics: f.topics, Subscriptions: f.subs, Revocations: f.revocations,
		Backend: f.backend, Signer: f.nats.signer, Limits: pubsub.StaticLimits(testLimits),
		Resync: time.Hour, Metrics: metrics,
	})
	project := uuid.New().String()
	acct := f.account(project)
	topic := f.topic(project, "orders")
	f.run()
	sub := f.subscription(project, topic.ID, "billing")
	f.run()
	require.Empty(t, metrics.allDrifts(), "first creation is not drift")

	// Act: Stream and Consumer are lost behind the service's back
	require.NoError(t, f.js(acct).DeleteStream(ctx, "orders"))
	f.makeDue("pubsub_topics", topic.ID)
	f.makeDue("pubsub_subscriptions", sub.ID)
	f.run()
	f.run()

	// Assert
	require.ElementsMatch(t, []string{"topic", "subscription"}, metrics.allDrifts())
}

// concurrencyProbe is a Backend that holds every EnsureStream for a moment and
// records how many were in flight at once.
type concurrencyProbe struct {
	pubsub.Backend

	inFlight    atomic.Int32
	maxInFlight atomic.Int32
}

func (p *concurrencyProbe) EnsureStream(ctx context.Context, acct pubsub.AccountRef, spec pubsub.StreamSpec) (bool, error) {
	n := p.inFlight.Add(1)
	defer p.inFlight.Add(-1)
	for {
		seen := p.maxInFlight.Load()
		if n <= seen || p.maxInFlight.CompareAndSwap(seen, n) {
			break
		}
	}
	time.Sleep(50 * time.Millisecond)
	return p.Backend.EnsureStream(ctx, acct, spec)
}

func TestConverger_ConvergesABatchConcurrently(t *testing.T) {
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	f.run() // the Account is ACTIVE before any Topic exists
	for i := range 8 {
		f.topic(project, fmt.Sprintf("topic-%d", i))
	}
	probe := &concurrencyProbe{Backend: f.backend}

	stats, err := f.newConvergerWith(probe, 0).RunOnce(context.Background())

	require.NoError(t, err)
	require.Equal(t, 8, stats.Handled)
	require.Zero(t, stats.Failed)
	require.Greater(t, probe.maxInFlight.Load(), int32(1), "rows of one batch should be converged in parallel")
}

func TestConverger_ConcurrencyOfOneConvergesRowsOneAtATime(t *testing.T) {
	f := newConvergerFixture(t)
	project := uuid.New().String()
	f.account(project)
	f.run()
	for i := range 4 {
		f.topic(project, fmt.Sprintf("topic-%d", i))
	}
	probe := &concurrencyProbe{Backend: f.backend}
	conv := pubsub.NewConverger(pubsub.ConvergerConfig{
		Accounts: f.accounts, Topics: f.topics, Subscriptions: f.subs, Revocations: f.revocations,
		Backend: probe, Signer: f.nats.signer, Limits: pubsub.StaticLimits(testLimits),
		Resync: time.Hour, Concurrency: 1,
	})

	stats, err := conv.RunOnce(context.Background())

	require.NoError(t, err)
	require.Equal(t, 4, stats.Handled)
	require.Equal(t, int32(1), probe.maxInFlight.Load())
}
