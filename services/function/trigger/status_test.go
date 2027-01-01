package trigger_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	fntrigger "github.com/lon9/minerva/services/function/trigger"
)

type fakeReporter struct {
	mu       sync.Mutex
	statuses []fntrigger.Status
	dropped  int
}

func (f *fakeReporter) Report(_ context.Context, _ fntrigger.Key, st fntrigger.Status) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statuses = append(f.statuses, st)
}

func (f *fakeReporter) Dropped(context.Context, fntrigger.Key) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dropped++
}

func (f *fakeReporter) states() []paasv1beta1.FunctionTriggerState {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []paasv1beta1.FunctionTriggerState
	for _, s := range f.statuses {
		out = append(out, s.State)
	}
	return out
}

func (f *fakeReporter) droppedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dropped
}

func TestManager_reportsWhyATriggerCannotBeServed(t *testing.T) {
	cases := map[string]struct {
		err  error
		want paasv1beta1.FunctionTriggerState
	}{
		"subscription missing": {fntrigger.ErrSubscriptionNotFound, paasv1beta1.FunctionTriggerSubscriptionNotFound},
		"consumer gone":        {fntrigger.ErrConsumerGone, paasv1beta1.FunctionTriggerSubscriptionNotFound},
		"anything else":        {context.DeadlineExceeded, paasv1beta1.FunctionTriggerError},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFakeStarts()
			f.fn = func(ctx context.Context, _ fntrigger.Spec, attempt int) error {
				if attempt == 1 {
					return tc.err
				}
				<-ctx.Done()
				return nil
			}
			reporter := &fakeReporter{}
			m := fntrigger.NewManager(f.start, 10*time.Millisecond)
			m.Reporter = reporter
			defer m.Stop()

			// Act
			m.Sync([]fntrigger.Spec{spec("a", "orders")})

			// Assert
			require.Eventually(t, func() bool { return len(reporter.states()) >= 1 }, 2*time.Second, 5*time.Millisecond)
			require.Equal(t, tc.want, reporter.states()[0])
			reporter.mu.Lock()
			defer reporter.mu.Unlock()
			require.NotEmpty(t, reporter.statuses[0].Message)
		})
	}
}

func TestManager_doesNotReportAStopOrAChange(t *testing.T) {
	// Arrange
	f := newFakeStarts()
	reporter := &fakeReporter{}
	m := fntrigger.NewManager(f.start, 10*time.Millisecond)
	m.Reporter = reporter
	a := spec("a", "orders")
	m.Sync([]fntrigger.Spec{a})
	require.Eventually(t, func() bool { return f.liveCount(a.Key) == 1 }, 2*time.Second, 5*time.Millisecond)

	// Act
	m.Sync(nil)
	m.Stop()

	// Assert
	require.Empty(t, reporter.states())
}

func TestConnector_reportsRunningOnceTheConsumerIsOpen(t *testing.T) {
	// Arrange
	nsrv, _ := startPlainNATS(t)
	fn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	t.Cleanup(fn.Close)
	ps := &fakePubSub{serverURL: nsrv.ClientURL(), ttl: time.Hour}
	reporter := &fakeReporter{}
	c := newConnector(ps, fn)
	c.Reporter = reporter
	ctx := t.Context()

	// Act
	go func() {
		_ = c.Start(ctx, fntrigger.Spec{Key: fntrigger.Key{Namespace: "env-1", Function: "fn-1", Trigger: "t"}, ProjectID: "p1", Topic: testStream, Subscription: testConsumer, Path: "/", BatchSize: 1})
	}()

	// Assert
	require.Eventually(t, func() bool { return len(reporter.states()) == 1 }, 5*time.Second, 20*time.Millisecond)
	require.Equal(t, paasv1beta1.FunctionTriggerRunning, reporter.states()[0])
}

func TestRunner_reportsAMessageThatRanOutOfDeliveries(t *testing.T) {
	// Arrange
	js, _ := startJetStream(t)
	cons, err := js.CreateConsumer(context.Background(), testStream, jetstream.ConsumerConfig{
		Durable: "limited", AckPolicy: jetstream.AckExplicitPolicy, AckWait: 5 * time.Second,
		FilterSubject: "t." + testStream, MaxDeliver: 2,
	})
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	t.Cleanup(srv.Close)
	_, err = js.Publish(context.Background(), "t."+testStream, []byte("x"))
	require.NoError(t, err)
	reporter := &fakeReporter{}
	runner := newRunner(cons, srv.URL)
	runner.Exhausted = func() { reporter.Dropped(context.Background(), fntrigger.Key{}) }

	// Act
	stop := runRunner(t, runner)
	require.Eventually(t, func() bool { return reporter.droppedCount() >= 1 }, 5*time.Second, 20*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	require.NoError(t, stop())

	// Assert: reported on the last allowed delivery only, once.
	require.Equal(t, 1, reporter.droppedCount())
}

func TestRunner_doesNotReportFailuresThatWillBeRetried(t *testing.T) {
	// Arrange: the default Consumer has no delivery limit.
	js, cons := startJetStream(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	t.Cleanup(srv.Close)
	_, err := js.Publish(context.Background(), "t."+testStream, []byte("x"))
	require.NoError(t, err)
	var calls int
	var mu sync.Mutex
	runner := newRunner(cons, srv.URL)
	runner.Exhausted = func() { mu.Lock(); calls++; mu.Unlock() }

	// Act
	stop := runRunner(t, runner)
	time.Sleep(600 * time.Millisecond)
	require.NoError(t, stop())

	// Assert
	mu.Lock()
	defer mu.Unlock()
	require.Zero(t, calls)
}

func newStatusWriter(t *testing.T, patches *int, now func() time.Time) (*fntrigger.StatusWriter, client.Client) {
	t.Helper()
	scheme, err := kubeclient.NewScheme()
	require.NoError(t, err)
	fn := &paasv1beta1.Function{Namespace: "env-1", Name: "fn-1"}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(fn).WithStatusSubresource(fn).
		WithInterceptorFuncs(interceptor.Funcs{SubResourcePatch: func(ctx context.Context, c client.Client, sub string, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
			*patches++
			return c.SubResource(sub).Patch(ctx, obj, patch, opts...)
		}}).Build()
	return fntrigger.NewStatusWriter(c, now), c
}

func getTriggers(t *testing.T, c client.Client) []paasv1beta1.FunctionTriggerStatus {
	t.Helper()
	var fn paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: "env-1", Name: "fn-1"}, &fn))
	return fn.Status.Triggers
}

var statusKey = fntrigger.Key{Namespace: "env-1", Function: "fn-1", Trigger: "orders"}

func TestStatusWriter_recordsStateAndKeepsTheTransitionTimeWhileItIsUnchanged(t *testing.T) {
	// Arrange
	var patches int
	clock := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	w, c := newStatusWriter(t, &patches, func() time.Time { return clock })

	// Act
	w.Report(context.Background(), statusKey, fntrigger.Status{State: paasv1beta1.FunctionTriggerSubscriptionNotFound, Message: "gone"})
	clock = clock.Add(time.Minute)
	w.Report(context.Background(), statusKey, fntrigger.Status{State: paasv1beta1.FunctionTriggerSubscriptionNotFound, Message: "gone"})
	clock = clock.Add(time.Minute)
	w.Report(context.Background(), statusKey, fntrigger.Status{State: paasv1beta1.FunctionTriggerRunning})

	// Assert: the identical second report wrote nothing.
	require.Equal(t, 2, patches)
	got := getTriggers(t, c)
	require.Len(t, got, 1)
	require.Equal(t, "orders", got[0].Name)
	require.Equal(t, paasv1beta1.FunctionTriggerRunning, got[0].State)
	require.Empty(t, got[0].Message)
	require.True(t, got[0].LastTransitionTime.Time.Equal(clock), "transition time = %s", got[0].LastTransitionTime)
}

func TestStatusWriter_recordsWhenAMessageWasDroppedAndKeepsTheState(t *testing.T) {
	// Arrange
	var patches int
	clock := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	w, c := newStatusWriter(t, &patches, func() time.Time { return clock })
	w.Report(context.Background(), statusKey, fntrigger.Status{State: paasv1beta1.FunctionTriggerRunning})

	// Act
	clock = clock.Add(time.Hour)
	w.Dropped(context.Background(), statusKey)

	// Assert
	got := getTriggers(t, c)
	require.Len(t, got, 1)
	require.Equal(t, paasv1beta1.FunctionTriggerRunning, got[0].State)
	require.NotNil(t, got[0].LastDroppedTime)
	require.True(t, got[0].LastDroppedTime.Time.Equal(clock))
}

func TestStatusWriter_survivesAMissingFunctionAndRetriesLater(t *testing.T) {
	// Arrange
	var patches int
	w, _ := newStatusWriter(t, &patches, time.Now)
	gone := fntrigger.Key{Namespace: "env-1", Function: "deleted", Trigger: "orders"}

	// Act / Assert: no panic, nothing written.
	w.Report(context.Background(), gone, fntrigger.Status{State: paasv1beta1.FunctionTriggerRunning})
	require.Zero(t, patches)
}
