// Package grpcserve runs a gRPC server until its context is cancelled (SIGTERM in
// the cmd/ binaries), then drains it. It is pkg/httpserve for grpc-go servers.
package grpcserve

import (
	"context"
	"errors"
	"net"
	"time"

	"google.golang.org/grpc"
)

// ErrDrainTimedOut is returned by Serve when in-flight calls did not finish
// within the shutdown timeout and the server was stopped forcefully.
var ErrDrainTimedOut = errors.New("grpcserve: in-flight calls did not finish before the shutdown timeout")

// Serve runs srv on lis until ctx is cancelled, then stops accepting new calls
// and waits up to shutdownTimeout for in-flight ones to finish before forcing
// the server down. A clean drain returns nil; a forced stop returns
// ErrDrainTimedOut.
func Serve(ctx context.Context, srv *grpc.Server, lis net.Listener, shutdownTimeout time.Duration) error {
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(lis) }()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	drained := make(chan struct{})
	go func() {
		srv.GracefulStop()
		close(drained)
	}()
	var drainErr error
	select {
	case <-drained:
	case <-time.After(shutdownTimeout):
		srv.Stop()
		<-drained
		drainErr = ErrDrainTimedOut
	}
	if err := <-serveErr; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return err
	}
	return drainErr
}
