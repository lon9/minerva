package httpserve_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/httpserve"
)

const testTimeout = 5 * time.Second

func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	lis, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = lis.Close() })
	return lis
}

// waitServing blocks until url answers, or fails the test.
func waitServing(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for time.Now().Before(deadline) {
		if resp, err := http.Get(url); err == nil {
			_ = resp.Body.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s never started serving", url)
}

func TestServeDrainsInFlightRequestsBeforeReturning(t *testing.T) {
	// Arrange: a request that is in flight when shutdown starts.
	entered := make(chan struct{})
	release := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
	})}
	lis := listenLocal(t)
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- httpserve.Serve(ctx, srv, lis, testTimeout) }()
	respCh := make(chan int, 1)
	go func() {
		resp, err := http.Get("http://" + lis.Addr().String())
		if err != nil {
			respCh <- -1
			return
		}
		_ = resp.Body.Close()
		respCh <- resp.StatusCode
	}()
	<-entered

	// Act
	cancel()

	// Assert
	select {
	case err := <-served:
		t.Fatalf("Serve returned (%v) while a request was in flight", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if got := <-respCh; got != http.StatusOK {
		t.Fatalf("in-flight request status = %d, want 200", got)
	}
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("Serve = %v, want nil after a clean drain", err)
		}
	case <-time.After(testTimeout):
		t.Fatal("Serve did not return after the request finished")
	}
}

func TestServeGivesUpOnAStuckRequestAfterTheTimeout(t *testing.T) {
	// Arrange: a request that never finishes.
	entered := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
	})}
	lis := listenLocal(t)
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- httpserve.Serve(ctx, srv, lis, 200*time.Millisecond) }()
	go func() {
		if resp, err := http.Get("http://" + lis.Addr().String()); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-entered

	// Act
	cancel()

	// Assert
	select {
	case err := <-served:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Serve = %v, want it to wrap context.DeadlineExceeded", err)
		}
	case <-time.After(testTimeout):
		t.Fatal("Serve never returned despite the shutdown timeout")
	}
}

func TestServeReturnsWhenTheListenerFails(t *testing.T) {
	// Arrange
	lis := listenLocal(t)
	_ = lis.Close()

	// Act
	err := httpserve.Serve(context.Background(), &http.Server{}, lis, testTimeout)

	// Assert
	if err == nil {
		t.Fatal("Serve on a closed listener returned nil")
	}
}

func TestAllStopsEveryServerWhenContextIsCancelled(t *testing.T) {
	// Arrange: two servers, each with a live listener.
	newServer := func() (httpserve.Endpoint, string) {
		lis := listenLocal(t)
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })}
		return httpserve.Endpoint{Server: srv, Listener: lis}, "http://" + lis.Addr().String()
	}
	a, urlA := newServer()
	b, urlB := newServer()
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- httpserve.All(ctx, testTimeout, a, b) }()
	for _, u := range []string{urlA, urlB} {
		waitServing(t, u)
	}

	// Act
	cancel()

	// Assert
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("All = %v, want nil after a clean drain", err)
		}
	case <-time.After(testTimeout):
		t.Fatal("All did not return after the context was cancelled")
	}
	for _, u := range []string{urlA, urlB} {
		if resp, err := http.Get(u); err == nil {
			_ = resp.Body.Close()
			t.Errorf("%s still serving after All returned", u)
		}
	}
}

func TestAllStopsTheOthersWhenOneServerFails(t *testing.T) {
	// Arrange: one healthy server and one whose listener is already closed.
	healthyLis := listenLocal(t)
	healthy := httpserve.Endpoint{Server: &http.Server{}, Listener: healthyLis}
	brokenLis := listenLocal(t)
	_ = brokenLis.Close()
	broken := httpserve.Endpoint{Server: &http.Server{}, Listener: brokenLis}

	// Act
	served := make(chan error, 1)
	go func() { served <- httpserve.All(context.Background(), testTimeout, healthy, broken) }()

	// Assert: the failure surfaces and takes the healthy server down with it,
	// rather than leaving a half-alive process behind.
	select {
	case err := <-served:
		if err == nil {
			t.Fatal("All returned nil though a listener failed")
		}
	case <-time.After(testTimeout):
		t.Fatal("All kept running after one server failed")
	}
	if resp, err := http.Get("http://" + healthyLis.Addr().String()); err == nil {
		_ = resp.Body.Close()
		t.Error("the healthy server is still serving after All returned")
	}
}

func TestNewServerServesHTTP1AndCleartextHTTP2(t *testing.T) {
	// Arrange: a real gRPC client speaks h2c (prior knowledge); a plain HTTP
	// client speaks HTTP/1.1. Both must reach the same handler.
	srv := httpserve.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Proto", r.Proto)
		w.WriteHeader(http.StatusOK)
	}))
	lis := listenLocal(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = httpserve.Serve(ctx, srv, lis, testTimeout) }()
	url := "http://" + lis.Addr().String()
	waitServing(t, url)

	h2Protocols := new(http.Protocols)
	h2Protocols.SetUnencryptedHTTP2(true)
	h2Client := &http.Client{Transport: &http.Transport{Protocols: h2Protocols}}

	// Act
	resp1, err1 := http.Get(url)
	resp2, err2 := h2Client.Get(url)

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("requests failed: http1 = %v, h2c = %v", err1, err2)
	}
	defer func() { _ = resp1.Body.Close(); _ = resp2.Body.Close() }()
	if got := resp1.Header.Get("X-Proto"); got != "HTTP/1.1" {
		t.Errorf("plain client proto = %q, want HTTP/1.1", got)
	}
	if got := resp2.Header.Get("X-Proto"); got != "HTTP/2.0" {
		t.Errorf("h2c client proto = %q, want HTTP/2.0", got)
	}
}

func TestNewServerBoundsHowLongAClientMayTakeToSendHeaders(t *testing.T) {
	// Act
	srv := httpserve.NewServer(http.NotFoundHandler())

	// Assert
	if srv.ReadHeaderTimeout <= 0 {
		t.Fatal("ReadHeaderTimeout is unset; a slow-header client could hold a connection forever")
	}
}
