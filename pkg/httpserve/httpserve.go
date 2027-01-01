// Package httpserve runs a service's HTTP servers until its context is
// cancelled (SIGTERM/SIGINT in every cmd/ binary), then drains them.
//
// Without it a binary that calls http.Server.Serve directly is killed
// mid-request on SIGTERM, and its deferred cleanups never run: queued audit
// events are lost, and the observability exporters are not flushed.
package httpserve

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// readHeaderTimeout guards a listener against slow-header clients.
const readHeaderTimeout = 5 * time.Second

// Endpoint is an HTTP server with the listener it serves on.
type Endpoint struct {
	Server   *http.Server
	Listener net.Listener
}

// NewServer builds an http.Server that serves handler over HTTP/1.1 and
// unencrypted HTTP/2, so a real gRPC client (which needs HTTP/2 framing) can
// reach a Connect handler without TLS. Setting http.Server.Protocols, rather
// than wrapping the handler in h2c.NewHandler, keeps Shutdown aware of the
// HTTP/2 connections: h2c.NewHandler hijacks them, so Shutdown would neither
// wait for their in-flight requests nor close them.
func NewServer(handler http.Handler) *http.Server {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	return &http.Server{
		Handler:           handler,
		Protocols:         protocols,
		ReadHeaderTimeout: readHeaderTimeout,
	}
}

// All runs every endpoint until ctx is cancelled or one of them ends, then
// drains the rest (each within shutdownTimeout) and returns every error
// joined, so a failure that triggered the shutdown is not hidden by a later
// drain timeout. A server that ends for any reason takes the others down with
// it, so the process never lingers with only some of its surfaces alive.
func All(ctx context.Context, shutdownTimeout time.Duration, endpoints ...Endpoint) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	errs := make(chan error, len(endpoints))
	for _, e := range endpoints {
		go func() {
			err := Serve(ctx, e.Server, e.Listener, shutdownTimeout)
			cancel()
			errs <- err
		}()
	}
	var failures []error
	for range endpoints {
		if err := <-errs; err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Serve runs srv on lis until ctx is cancelled, then stops accepting requests
// and waits up to shutdownTimeout for in-flight ones to finish. A timed-out
// drain force-closes the remaining connections and returns an error wrapping
// context.DeadlineExceeded.
func Serve(ctx context.Context, srv *http.Server, lis net.Listener, shutdownTimeout time.Duration) error {
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(lis) }()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		return fmt.Errorf("httpserve: shutdown: %w", err)
	}
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
