package pubsub_test

// Benchmarks for the convergence loop (pubsub-service-design.md 4). Run
// explicitly (they start a real Postgres container and an embedded Tenant
// NATS, and are not part of `go test`):
//
//	go test ./services/pubsub/ -run '^$' -bench Converger -benchtime 3x
//
// One embedded single-node nats-server (Replicas=1) and one Postgres container
// on the developer's machine, so the numbers are a floor and a relative
// comparison, not a production capacity figure: a 3-node Tenant cluster adds
// Raft round trips to every Stream/Consumer write.

import (
	"context"
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/lon9/minerva/services/pubsub"
)

const (
	benchTopicsPerAccount = 5
	benchSubsPerTopic     = 2
)

// seedConvergedProjects creates accounts Projects with benchTopicsPerAccount
// Topics of benchSubsPerTopic Subscriptions each, and converges them all.
func seedConvergedProjects(b *testing.B, f *convergerFixture, accounts int) {
	b.Helper()
	seedProjects(b, f, accounts)
}

// seedProjects creates and converges the Projects and returns the rows handled.
// A Subscription needs an ACTIVE Topic, which needs an ACTIVE Account, so the
// three kinds are created and converged in turn.
func seedProjects(b *testing.B, f *convergerFixture, accounts int) int {
	b.Helper()
	projects := make([]string, accounts)
	for i := range projects {
		projects[i] = uuid.New().String()
		f.account(projects[i])
	}
	handled := drainAll(b, f)
	topicIDs := map[string][]string{}
	for _, project := range projects {
		for ti := range benchTopicsPerAccount {
			topic := f.topic(project, fmt.Sprintf("topic-%d", ti))
			topicIDs[project] = append(topicIDs[project], topic.ID)
		}
	}
	handled += drainAll(b, f)
	for project, ids := range topicIDs {
		for _, id := range ids {
			for si := range benchSubsPerTopic {
				f.subscription(project, id, fmt.Sprintf("sub-%d", si))
			}
		}
	}
	return handled + drainAll(b, f)
}

// drain runs the Converger until it finds nothing due and returns the rows it
// handled.
func drain(b *testing.B, conv *pubsub.Converger) int {
	b.Helper()
	handled := 0
	for {
		stats, err := conv.RunOnce(context.Background())
		if err != nil {
			b.Fatalf("run once: %v", err)
		}
		if stats.Handled == 0 {
			return handled
		}
		handled += stats.Handled
	}
}

// drainAll converges new rows to ACTIVE. A Topic whose Account is not ACTIVE
// yet fails once and backs off, so pending rows are made due between passes.
func drainAll(b *testing.B, f *convergerFixture) int {
	b.Helper()
	handled := 0
	for range 3 {
		handled += drain(b, f.conv)
		for _, table := range []string{"pubsub_topics", "pubsub_subscriptions"} {
			f.makeDueWhere(table, "state = 'PENDING'")
		}
	}
	return handled + drain(b, f.conv)
}

func (f *convergerFixture) makeDueWhere(table, where string) {
	f.t.Helper()
	_, err := f.pool.Exec(context.Background(),
		fmt.Sprintf(`UPDATE %s SET next_attempt_at = now() WHERE state <> 'DELETED' AND %s`, table, where))
	if err != nil {
		f.t.Fatalf("make %s due: %v", table, err)
	}
}

// BenchmarkConvergerResync measures the steady-state resync pass: every row is
// ACTIVE and due again, so each one is re-verified against NATS and its
// next_attempt_at is rewritten. The rows/s it reports bounds how many rows one
// replica can keep fresh per Resync interval.
func BenchmarkConvergerResync(b *testing.B) {
	for _, kind := range []struct{ name, table string }{
		{"accounts", "pubsub_accounts"},
		{"topics", "pubsub_topics"},
		{"subscriptions", "pubsub_subscriptions"},
	} {
		b.Run(kind.name, func(b *testing.B) {
			f := newConvergerFixture(b)
			seedConvergedProjects(b, f, 20)
			var handled int
			var spent time.Duration
			for i := 0; i < b.N; i++ {
				f.makeDueWhere(kind.table, "true")
				start := time.Now()
				handled += drain(b, f.conv)
				spent += time.Since(start)
			}
			b.ReportMetric(float64(handled)/spent.Seconds(), "rows/s")
			b.ReportMetric(float64(spent.Microseconds())/float64(handled), "µs/row")
		})
	}
}

// BenchmarkConvergerCreate measures converging a brand-new Project: the first
// push of its Account JWT, then its Streams and Consumers.
func BenchmarkConvergerCreate(b *testing.B) {
	f := newConvergerFixture(b)
	var handled int
	var spent time.Duration
	for i := 0; i < b.N; i++ {
		start := time.Now()
		handled += seedProjects(b, f, 1)
		spent += time.Since(start)
	}
	b.ReportMetric(float64(handled)/spent.Seconds(), "rows/s")
	b.ReportMetric(float64(spent.Microseconds())/float64(handled), "µs/row")
}

// nopBackend accepts everything, which leaves only the Postgres side of a pass.
type nopBackend struct{}

func (nopBackend) PushAccountJWT(context.Context, string, string) error { return nil }
func (nopBackend) DeleteAccount(context.Context, string) error          { return nil }
func (nopBackend) EnsureStream(context.Context, pubsub.AccountRef, pubsub.StreamSpec) (bool, error) {
	return false, nil
}
func (nopBackend) DeleteStream(context.Context, pubsub.AccountRef, string) error { return nil }
func (nopBackend) EnsureConsumer(context.Context, pubsub.AccountRef, pubsub.ConsumerSpec) (bool, error) {
	return false, nil
}
func (nopBackend) DeleteConsumer(context.Context, pubsub.AccountRef, string, string) error {
	return nil
}

// delayBackend adds a fixed latency to every call, standing in for the network
// and Raft round trips of a 3-node Tenant cluster, which a single embedded
// server does not have. The delay is a modeled value, not a measurement.
type delayBackend struct {
	pubsub.Backend
	delay time.Duration
}

func (d delayBackend) PushAccountJWT(ctx context.Context, key, token string) error {
	time.Sleep(d.delay)
	return d.Backend.PushAccountJWT(ctx, key, token)
}

func (d delayBackend) EnsureStream(ctx context.Context, a pubsub.AccountRef, s pubsub.StreamSpec) (bool, error) {
	time.Sleep(d.delay)
	return d.Backend.EnsureStream(ctx, a, s)
}

func (d delayBackend) EnsureConsumer(ctx context.Context, a pubsub.AccountRef, s pubsub.ConsumerSpec) (bool, error) {
	time.Sleep(d.delay)
	return d.Backend.EnsureConsumer(ctx, a, s)
}

// BenchmarkConvergerResyncBackend splits the resync cost of Topics between
// Postgres and the Backend ("nop" is the Postgres cost alone, "nats" the
// embedded server, "nats+5ms" a modeled cluster round trip) and across
// Converger concurrency.
func BenchmarkConvergerResyncBackend(b *testing.B) {
	f := newConvergerFixture(b)
	seedConvergedProjects(b, f, 20)
	for _, c := range []struct {
		name    string
		backend pubsub.Backend
	}{
		{"nop", nopBackend{}},
		{"nats", f.backend},
		{"nats+5ms", delayBackend{Backend: f.backend, delay: 5 * time.Millisecond}},
	} {
		for _, concurrency := range []int{1, 4, 8, 16} {
			b.Run(fmt.Sprintf("%s/concurrency=%d", c.name, concurrency), func(b *testing.B) {
				conv := f.newConvergerWith(c.backend, concurrency)
				var handled int
				var spent time.Duration
				for i := 0; i < b.N; i++ {
					f.makeDueWhere("pubsub_topics", "true")
					start := time.Now()
					handled += drain(b, conv)
					spent += time.Since(start)
				}
				b.ReportMetric(float64(handled)/spent.Seconds(), "rows/s")
				b.ReportMetric(float64(spent.Microseconds())/float64(handled), "µs/row")
			})
		}
	}
}

// BenchmarkIssueCredentials measures the user-facing credential path, in
// parallel as concurrent clients would call it: up to three Postgres reads and
// one local signature.
func BenchmarkIssueCredentials(b *testing.B) {
	f := newServiceFixture(b, roomyQuota)
	project := uuid.New().String()
	topic := f.activeTopic(b, project, "orders")
	sub, err := f.svc.CreateSubscription(context.Background(), pubsub.CreateSubscriptionInput{ProjectID: project, TopicID: topic.ID, Name: "billing"})
	if err != nil {
		b.Fatalf("create subscription: %v", err)
	}
	if _, err := f.subs.TransitionState(context.Background(), sub.ID, "PENDING", "ACTIVE"); err != nil {
		b.Fatalf("activate subscription: %v", err)
	}
	userKey := newUserKey(b)
	for _, in := range []pubsub.IssueInput{
		{Role: "PUBLISHER", TopicID: topic.ID},
		{Role: "SUBSCRIBER", SubscriptionID: sub.ID},
	} {
		in.ProjectID, in.UserPublicKey = project, userKey
		b.Run(in.Role, func(b *testing.B) {
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if _, err := f.svc.IssueCredentials(context.Background(), in); err != nil {
						b.Errorf("issue: %v", err)
						return
					}
				}
			})
		})
	}
}
