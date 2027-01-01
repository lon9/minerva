package caller

import (
	"errors"
	"fmt"

	"github.com/lon9/minerva/pkg/connecterr"

	"connectrpc.com/connect/v2"
)

// ClusterScopedName is the service_name a workload cluster's account of
// service is registered under: "<service>-<clusterID>" (DES-02, CF-06). The
// platform side of the service keeps the bare name.
func ClusterScopedName(service, clusterID string) string {
	return service + "-" + clusterID
}

var errNotInCluster = errors.New("caller: not a credential of this cluster")

// RequireClusterOf confines a trusted service to the cluster a Project lives
// on. The bare service name (the platform side, same trust domain as this
// service) passes for every cluster; a workload cluster's account passes only
// for the cluster its registered name carries. A group-only account names no
// cluster and is refused. The answer is NotFound so a cluster cannot probe
// another cluster's Projects.
func (c Caller) RequireClusterOf(service, clusterID string) error {
	if !c.IsTrustedSystemService || clusterID == "" {
		return connect.NewError(connect.CodeNotFound, errNotInCluster.Error()).WithCause(errNotInCluster)
	}
	if c.ServiceName == service || c.ServiceName == ClusterScopedName(service, clusterID) {
		return nil
	}
	return connecterr.Cause(connect.CodeNotFound, fmt.Errorf("%w: %q", errNotInCluster, c.ServiceName))
}
