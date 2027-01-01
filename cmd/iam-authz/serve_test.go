package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/httpserve"
)

func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	lis, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return lis
}

func TestServeAnswersAForwardAuthCheckThatIsInFlightOnShutdown(t *testing.T) {
	// Arrange
	entered, release := make(chan struct{}), make(chan struct{})
	httpServer := httpserve.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		_, _ = io.WriteString(w, "ok")
	}))
	grpcListener, httpListener := listenLocal(t), listenLocal(t)
	ctx, shutdown := context.WithCancel(context.Background())
	defer shutdown()
	served, answered := make(chan error, 1), make(chan error, 1)
	go func() { served <- serve(ctx, grpc.NewServer(), grpcListener, httpServer, httpListener) }()
	go func() {
		resp, err := http.Get("http://" + httpListener.Addr().String())
		if err == nil {
			_, err = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}
		answered <- err
	}()
	<-entered

	// Act
	shutdown()
	time.Sleep(100 * time.Millisecond)
	close(release)

	// Assert
	if err := <-answered; err != nil {
		t.Errorf("in-flight check = %v, want an answer", err)
	}
	if err := <-served; err != nil {
		t.Errorf("serve = %v, want nil after a clean drain", err)
	}
}

func TestServeEndsWithAnErrorWhenOneListenerFails(t *testing.T) {
	for name, failing := range map[string]int{"grpc": 0, "http": 1} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			listeners := []net.Listener{listenLocal(t), listenLocal(t)}
			_ = listeners[failing].Close()
			served := make(chan error, 1)

			// Act
			go func() {
				served <- serve(context.Background(), grpc.NewServer(), listeners[0], httpserve.NewServer(http.NotFoundHandler()), listeners[1])
			}()

			// Assert
			select {
			case err := <-served:
				if err == nil {
					t.Error("serve returned nil although a listener failed")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("serve kept running with only one listener alive")
			}
		})
	}
}
