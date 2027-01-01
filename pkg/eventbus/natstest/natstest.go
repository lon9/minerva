// Package natstest starts an in-process NATS server with JetStream for tests
// (ADR-0090 Decision 8). It needs no Docker, so it is unaffected by the
// WSL2/Docker flakiness noted in AGENTS.md.
package natstest

import (
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
)

const readyTimeout = 10 * time.Second

// NewServer starts a JetStream-enabled NATS server on a random local port with
// a temporary store directory, and returns its client URL. The server is shut
// down automatically via t.Cleanup.
func NewServer(t *testing.T) string {
	t.Helper()
	s, err := server.NewServer(&server.Options{
		Host:      "127.0.0.1",
		Port:      -1,
		JetStream: true,
		StoreDir:  t.TempDir(),
		NoLog:     true,
		NoSigs:    true,
	})
	if err != nil {
		t.Fatalf("natstest: new server: %v", err)
	}
	go s.Start()
	if !s.ReadyForConnections(readyTimeout) {
		s.Shutdown()
		t.Fatal("natstest: server not ready for connections")
	}
	t.Cleanup(func() {
		s.Shutdown()
		s.WaitForShutdown()
	})
	return s.ClientURL()
}
