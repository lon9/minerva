package main

import (
	"fmt"
	"net"
	"os"
)

// socketMode matches design doc 6.4: owner/group rw only, no access for
// others. In production a k8s fsGroup (deploy/helm/iam-nodeagent's
// socketGID) owns the group so only same-GID client Pods can connect, on
// top of the hostPath mount itself (defense in depth). Locally the group is
// whatever the running process's primary group is.
const socketMode = 0o660

// newSocketListener publishes a Unix Domain Socket listener at socketPath,
// the same transport pkg/authz.Dial (and production's DaemonSet) expects.
// It removes any stale socket file left behind by a previous, uncleanly
// terminated run first, since net.Listen("unix", ...) otherwise treats an
// existing path as "address already in use".
func newSocketListener(socketPath string) (net.Listener, error) {
	if err := os.Remove(socketPath); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("iam-nodeagent: remove stale socket %s: %w", socketPath, err)
	}

	lis, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("iam-nodeagent: listen unix %s: %w", socketPath, err)
	}

	if err := os.Chmod(socketPath, socketMode); err != nil {
		lis.Close()
		return nil, fmt.Errorf("iam-nodeagent: chmod socket %s: %w", socketPath, err)
	}

	return lis, nil
}
