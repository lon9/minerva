package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestNewSocketListener_CreatesSocketWithMode0660 guards design doc 6.4's
// permission requirement: in production a k8s fsGroup owns the socket's
// group so only same-GID client Pods can connect (defense in depth on top
// of the hostPath mount itself); locally the same mode still restricts the
// socket to the owner and group of the process that created it.
func TestNewSocketListener_CreatesSocketWithMode0660(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "authz.sock")

	lis, err := newSocketListener(socketPath)
	if err != nil {
		t.Fatalf("newSocketListener: %v", err)
	}
	defer lis.Close()

	info, err := os.Stat(socketPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o660 {
		t.Errorf("socket mode = %o, want %o", got, 0o660)
	}
}

// TestNewSocketListener_RemovesStaleSocketFile guards against a Node Agent
// that was killed uncleanly (no defer/signal handler ran to remove its
// socket file) refusing to restart because net.Listen("unix", ...) treats
// an existing path as "address already in use".
func TestNewSocketListener_RemovesStaleSocketFile(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "authz.sock")
	if err := os.WriteFile(socketPath, []byte("stale"), 0o644); err != nil {
		t.Fatalf("seed stale socket file: %v", err)
	}

	lis, err := newSocketListener(socketPath)
	if err != nil {
		t.Fatalf("newSocketListener did not recover from a stale socket file: %v", err)
	}
	defer lis.Close()
}

// TestNewSocketListener_FailsOnUnwritableDirectory guards against silently
// swallowing a permissions/path error - callers need to see why the Node
// Agent couldn't start rather than a generic later failure.
func TestNewSocketListener_FailsOnUnwritableDirectory(t *testing.T) {
	_, err := newSocketListener(filepath.Join(t.TempDir(), "no-such-dir", "authz.sock"))
	if err == nil {
		t.Fatal("expected an error for a socket path in a non-existent directory, got nil")
	}
}
