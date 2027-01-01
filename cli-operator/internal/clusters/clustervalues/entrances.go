package clustervalues

import (
	"net"
	"slices"
	"strconv"
)

// Entrance is one of the names under the Platform's domain that a workload
// cluster connects to.
type Entrance struct {
	Name string
	Port int
	// Workload marks the Platform's workload entry point, which the cluster's
	// controllers connect to and whose certificate comes from the installation's
	// private server CA. The others are publicly certified, and tenant Pods
	// connect to them too.
	Workload bool
	// On is the cluster that serves it, and so where the network must be open:
	// "platform", "storage" or "nats".
	On string
}

// Dedicated says which data services run in clusters of their own.
type Dedicated struct{ Storage, NATS bool }

// Dedicated is what the Platform's file says of its data clusters.
func (p PlatformConnection) Dedicated() Dedicated {
	return Dedicated{Storage: p.Storage != nil, NATS: p.NATS != nil}
}

// Address is the entrance as host:port.
func (e Entrance) Address(domain string) string {
	return net.JoinHostPort(e.Host(domain), strconv.Itoa(e.Port))
}

// Host is the entrance's name under the Platform's domain.
func (e Entrance) Host(domain string) string { return e.Name + "." + domain }

// PlatformEntrances are the workload entry point, the public API, registry and
// S3, and the tenant NATS. With a Storage cluster, S3 has only its public
// entrance, that cluster's.
func PlatformEntrances(dedicated Dedicated) []Entrance {
	names := []string{"workload", "hydra", "iam-authz", "otlp"}
	if !dedicated.Storage {
		names = append(names, "s3")
	}
	var entrances []Entrance
	for _, name := range names {
		entrances = append(entrances, Entrance{Name: name, Port: workloadEntryPort, Workload: true, On: "platform"})
	}
	for _, name := range []string{"api", "registry"} {
		entrances = append(entrances, Entrance{Name: name, Port: publicPort, On: "platform"})
	}
	s3 := Entrance{Name: "s3", Port: publicPort, On: "platform"}
	if dedicated.Storage {
		s3.On = "storage"
	}
	nats := Entrance{Name: "nats", Port: tenantNATSPort, On: "platform"}
	if dedicated.NATS {
		nats.On = "nats"
	}
	return append(entrances, s3, nats)
}

// PlatformCAConfigMap holds the CA of the workload entry point's certificate,
// under PlatformCAKey, in each of PlatformCANamespaces of a workload cluster.
const (
	PlatformCAConfigMap = "platform-ca"
	PlatformCAKey       = "ca.crt"
)

// PlatformCANamespaces are where a workload cluster's controllers verify the
// Platform's workload entry point.
func PlatformCANamespaces() []string {
	return slices.Clone([]string{"paas-system", "build", "database", "function"})
}
