package trigger_test

import (
	"context"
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

	fntrigger "github.com/lon9/minerva/services/function/trigger"
)

const (
	testStream   = "orders"
	testConsumer = "to-fn"
)

// startJetStream runs an embedded nats-server and returns a JetStream handle
// with one stream and one durable pull Consumer, shaped like a PubSub
// Subscription (stream = Topic name, consumer = Subscription name).
func startJetStream(t *testing.T) (jetstream.JetStream, jetstream.Consumer) {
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
	ctx := context.Background()
	_, err = js.CreateStream(ctx, jetstream.StreamConfig{Name: testStream, Subjects: []string{"t." + testStream}})
	require.NoError(t, err)
	cons, err := js.CreateConsumer(ctx, testStream, jetstream.ConsumerConfig{
		Durable:       testConsumer,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       5 * time.Second,
		FilterSubject: "t." + testStream,
	})
	require.NoError(t, err)
	return js, cons
}

func runRunner(t *testing.T, r fntrigger.Runner) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	return func() error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("Runner.Run did not return after the context was cancelled")
			return nil
		}
	}
}

func newRunner(cons jetstream.Consumer, url string) fntrigger.Runner {
	return fntrigger.Runner{
		Consumer:  cons,
		Delivery:  fntrigger.Delivery{Client: fntrigger.NewClient(), URL: url, Source: "/projects/p1/topics/orders", Timeout: 2 * time.Second},
		BatchSize: 5,
		FetchWait: 200 * time.Millisecond,
		NakDelay:  50 * time.Millisecond,
	}
}

func TestRunner_deliversEachMessageAsBinaryCloudEventAndAcks(t *testing.T) {
	// Arrange
	js, cons := startJetStream(t)
	type call struct {
		header http.Header
		body   string
	}
	var mu sync.Mutex
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 64)
		n, _ := r.Body.Read(buf)
		mu.Lock()
		calls = append(calls, call{header: r.Header.Clone(), body: string(buf[:n])})
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	_, err := js.PublishMsg(context.Background(), &nats.Msg{Subject: "t." + testStream, Data: []byte(`{"id":1}`), Header: nats.Header{"Content-Type": []string{"application/json"}}})
	require.NoError(t, err)

	// Act
	stop := runRunner(t, newRunner(cons, srv.URL+"/hook"))
	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(calls) == 1 }, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, stop())

	// Assert
	got := calls[0]
	require.Equal(t, `{"id":1}`, got.body)
	require.Equal(t, "1.0", got.header.Get("ce-specversion"))
	require.Equal(t, "orders/1", got.header.Get("ce-id"))
	require.Equal(t, "/projects/p1/topics/orders", got.header.Get("ce-source"))
	require.Equal(t, fntrigger.EventType, got.header.Get("ce-type"))
	require.NotEmpty(t, got.header.Get("ce-time"))
	require.Equal(t, "application/json", got.header.Get("Content-Type"))
	info, err := cons.Info(context.Background())
	require.NoError(t, err)
	require.Zero(t, info.NumAckPending)
	require.Zero(t, info.NumPending)
}

func TestRunner_redeliversAfterANon2xxResponse(t *testing.T) {
	// Arrange
	js, cons := startJetStream(t)
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	_, err := js.Publish(context.Background(), "t."+testStream, []byte("x"))
	require.NoError(t, err)

	// Act
	stop := runRunner(t, newRunner(cons, srv.URL))
	require.Eventually(t, func() bool { return attempts.Load() == 2 }, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, stop())

	// Assert
	require.Eventually(t, func() bool {
		info, err := cons.Info(context.Background())
		return err == nil && info.NumAckPending == 0 && info.NumPending == 0
	}, 5*time.Second, 20*time.Millisecond)
}

func TestRunner_treatsARedirectAsAFailedDelivery(t *testing.T) {
	// Arrange
	js, cons := startJetStream(t)
	var followed atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Store(true) }))
	t.Cleanup(other.Close)
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	_, err := js.Publish(context.Background(), "t."+testStream, []byte("x"))
	require.NoError(t, err)

	// Act
	stop := runRunner(t, newRunner(cons, srv.URL))
	require.Eventually(t, func() bool { return attempts.Load() >= 2 }, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, stop())

	// Assert
	require.False(t, followed.Load(), "the redirect target must never be called")
}

func TestRunner_returnsWhenTheConsumerIsGone(t *testing.T) {
	// Arrange
	js, cons := startJetStream(t)
	require.NoError(t, js.DeleteConsumer(context.Background(), testStream, testConsumer))

	// Act
	err := newRunner(cons, "http://127.0.0.1:1").Run(context.Background())

	// Assert
	require.ErrorIs(t, err, fntrigger.ErrConsumerGone)
}
