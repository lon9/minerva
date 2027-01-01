// Package leaderelect turns the LEADER_ELECT / POD_NAMESPACE environment into
// controller-runtime leader-election options, so a controller Deployment can
// run more than one replica with a single active reconciler (scalability-design
// 4.6). Election is off unless asked for: a dev host or a single-replica
// release needs no Lease.
package leaderelect

import (
	"fmt"
	"strconv"
	"strings"

	ctrl "sigs.k8s.io/controller-runtime"
)

const (
	// EnvEnabled switches leader election on ("true"/"1").
	EnvEnabled = "LEADER_ELECT"
	// EnvNamespace is the namespace the Lease lives in (the Pod's own, via the downward API).
	EnvNamespace = "POD_NAMESPACE"
)

// Apply returns opts with leader election configured from getenv. electionID
// names the Lease and must be unique per controller within a namespace.
// opts is not modified.
func Apply(opts ctrl.Options, getenv func(string) string, electionID string) (ctrl.Options, error) {
	raw := strings.TrimSpace(getenv(EnvEnabled))
	if raw == "" {
		return opts, nil
	}
	enabled, err := strconv.ParseBool(raw)
	if err != nil {
		return opts, fmt.Errorf("%s=%q: %w", EnvEnabled, raw, err)
	}
	if !enabled {
		return opts, nil
	}
	ns := strings.TrimSpace(getenv(EnvNamespace))
	if ns == "" {
		return opts, fmt.Errorf("%s is required when %s is on", EnvNamespace, EnvEnabled)
	}
	opts.LeaderElection = true
	opts.LeaderElectionID = electionID
	opts.LeaderElectionNamespace = ns
	// Hand the Lease back on shutdown so a rolling update does not wait out the lease duration.
	opts.LeaderElectionReleaseOnCancel = true
	return opts, nil
}
