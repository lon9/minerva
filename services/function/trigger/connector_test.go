package trigger_test

import (
	"context"
	"iter"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	fntrigger "github.com/lon9/minerva/services/function/trigger"
)

type fakePubSub struct {
	serverURL string
	ttl       time.Duration
	issued    atomic.Int32
	mu        sync.Mutex
	lastReq   *pubsubv1.IssueCredentialsRequest
}

func (f *fakePubSub) ListTopics(_ context.Context, projectID string) iter.Seq2[*pubsubv1.Topic, error] {
	return func(yield func(*pubsubv1.Topic, error) bool) {
		if !yield(&pubsubv1.Topic{TopicId: "topic-id-0", ProjectId: projectID, Name: "other", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}}, nil) {
			return
		}
		yield(&pubsubv1.Topic{TopicId: "topic-id-1", ProjectId: projectID, Name: testStream, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}}, nil)
	}
}

func (f *fakePubSub) ListSubscriptions(_ context.Context, _, topicID string) iter.Seq2[*pubsubv1.Subscription, error] {
	return func(yield func(*pubsubv1.Subscription, error) bool) {
		if topicID != "topic-id-1" {
			return
		}
		yield(&pubsubv1.Subscription{SubscriptionId: "sub-id-1", TopicId: topicID, Name: testConsumer, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}}, nil)
	}
}

func (f *fakePubSub) IssueCredentials(_ context.Context, req *pubsubv1.IssueCredentialsRequest) (*pubsubv1.IssueCredentialsResponse, error) {
	f.issued.Add(1)
	f.mu.Lock()
	f.lastReq = req
	f.mu.Unlock()
	return &pubsubv1.IssueCredentialsResponse{UserJwt: "jwt", ServerUrl: f.serverURL, ExpireTime: timestamppb.New(time.Now().Add(f.ttl))}, nil
}

func startPlainNATS(t *testing.T) (*server.Server, jetstream.JetStream) {
	t.Helper()
	srv, err := server.NewServer(&server.Options{Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	require.NoError(t, err)
	go srv.Start()
	require.True(t, srv.ReadyForConnections(10*time.Second))
	t.Cleanup(srv.Shutdown)
	nc, err := nats.Connect(srv.ClientURL())
	require.NoError(t, err)
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	require.NoError(t, err)
	_, err = js.CreateStream(context.Background(), jetstream.StreamConfig{Name: testStream, Subjects: []string{"t." + testStream}})
	require.NoError(t, err)
	_, err = js.CreateConsumer(context.Background(), testStream, jetstream.ConsumerConfig{Durable: testConsumer, AckPolicy: jetstream.AckExplicitPolicy, FilterSubject: "t." + testStream})
	require.NoError(t, err)
	return srv, js
}

func newConnector(ps *fakePubSub, srv *httptest.Server) *fntrigger.Connector {
	return &fntrigger.Connector{
		PubSub:        ps,
		Dial:          func(url, _, _ string, _ nats.SignatureHandler) (*nats.Conn, error) { return nats.Connect(url) },
		HTTPClient:    fntrigger.NewClient(),
		FunctionURL:   func(fntrigger.Spec) string { return srv.URL },
		CredentialTTL: time.Hour,
		RenewBefore:   10 * time.Minute,
		FetchWait:     100 * time.Millisecond,
		NakDelay:      50 * time.Millisecond,
		CallTimeout:   2 * time.Second,
	}
}

func TestConnector_resolvesNamesIssuesASubscriberCredentialAndDelivers(t *testing.T) {
	// Arrange
	nsrv, js := startPlainNATS(t)
	var got atomic.Int32
	fn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("ce-source") == "/projects/p1/topics/"+testStream {
			got.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(fn.Close)
	ps := &fakePubSub{serverURL: nsrv.ClientURL(), ttl: time.Hour}
	_, err := js.Publish(context.Background(), "t."+testStream, []byte("x"))
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	// Act
	go func() {
		done <- newConnector(ps, fn).Start(ctx, fntrigger.Spec{
			Key: fntrigger.Key{Namespace: "env-1", Function: "fn-1", Trigger: "t"}, ProjectID: "p1", Topic: testStream, Subscription: testConsumer, Path: "/", BatchSize: 1,
		})
	}()
	require.Eventually(t, func() bool { return got.Load() == 1 }, 5*time.Second, 20*time.Millisecond)
	cancel()

	// Assert
	require.NoError(t, <-done)
	ps.mu.Lock()
	defer ps.mu.Unlock()
	require.Equal(t, pubsubv1.CredentialRole_CREDENTIAL_ROLE_SUBSCRIBER, ps.lastReq.GetRole())
	require.Equal(t, "sub-id-1", ps.lastReq.GetSubscriptionId())
	require.Equal(t, "p1", ps.lastReq.GetProjectId())
	require.Equal(t, int64(3600), ps.lastReq.GetTtlSeconds())
	require.Equal(t, byte('U'), ps.lastReq.GetUserPublicKey()[0])
}

func TestConnector_renewsTheCredentialBeforeItExpires(t *testing.T) {
	// Arrange
	nsrv, _ := startPlainNATS(t)
	fn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	t.Cleanup(fn.Close)
	ps := &fakePubSub{serverURL: nsrv.ClientURL(), ttl: 300 * time.Millisecond}
	c := newConnector(ps, fn)
	c.RenewBefore = 200 * time.Millisecond
	ctx := t.Context()

	// Act
	go func() {
		_ = c.Start(ctx, fntrigger.Spec{Key: fntrigger.Key{Namespace: "env-1", Function: "fn-1", Trigger: "t"}, ProjectID: "p1", Topic: testStream, Subscription: testConsumer, Path: "/", BatchSize: 1})
	}()

	// Assert
	require.Eventually(t, func() bool { return ps.issued.Load() >= 3 }, 5*time.Second, 20*time.Millisecond)
}

func TestConnector_failsWhenTheSubscriptionDoesNotExist(t *testing.T) {
	// Arrange
	nsrv, _ := startPlainNATS(t)
	fn := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(fn.Close)
	ps := &fakePubSub{serverURL: nsrv.ClientURL(), ttl: time.Hour}

	// Act
	err := newConnector(ps, fn).Start(context.Background(), fntrigger.Spec{ProjectID: "p1", Topic: testStream, Subscription: "missing"})

	// Assert
	require.ErrorIs(t, err, fntrigger.ErrSubscriptionNotFound)
	require.Zero(t, ps.issued.Load())
}

func TestConnector_reconnectsWithANewCredentialWhenTheConnectionIsClosed(t *testing.T) {
	// Arrange: a long-lived credential, so only the closed connection can trigger the renewal.
	nsrv, js := startPlainNATS(t)
	var got atomic.Int32
	fn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { got.Add(1); w.WriteHeader(http.StatusOK) }))
	t.Cleanup(fn.Close)
	ps := &fakePubSub{serverURL: nsrv.ClientURL(), ttl: time.Hour}
	conns := make(chan *nats.Conn, 4)
	c := newConnector(ps, fn)
	c.Dial = func(url, _, _ string, _ nats.SignatureHandler) (*nats.Conn, error) {
		nc, err := nats.Connect(url)
		if err == nil {
			conns <- nc
		}
		return nc, err
	}
	ctx := t.Context()
	go func() {
		_ = c.Start(ctx, fntrigger.Spec{Key: fntrigger.Key{Namespace: "env-1", Function: "fn-1", Trigger: "t"}, ProjectID: "p1", Topic: testStream, Subscription: testConsumer, Path: "/", BatchSize: 1})
	}()
	first := <-conns
	_, err := js.Publish(context.Background(), "t."+testStream, []byte("x"))
	require.NoError(t, err)
	require.Eventually(t, func() bool { return got.Load() == 1 }, 5*time.Second, 20*time.Millisecond) // the first connection is serving

	// Act: the client gives up reconnecting (MaxReconnects exhausted), which closes the connection.
	first.Close()

	// Assert
	require.Eventually(t, func() bool { return ps.issued.Load() >= 2 }, 5*time.Second, 20*time.Millisecond)
}
