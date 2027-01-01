// Package clusterarch names the CPU architecture of a workload cluster
// (ADR-0144: one cluster has one architecture) and what each one can do.
package clusterarch

// The architectures a workload cluster can have, as GOARCH spells them.
const (
	AMD64 = "amd64"
	ARM64 = "arm64"
)

// Valid reports whether arch is a supported cluster architecture.
func Valid(arch string) bool { return arch == AMD64 || arch == ARM64 }

// SupportsBuildpacks reports whether Buildpacks builds can run on a cluster of
// this architecture: the builder images exist for amd64 only. An unknown (empty)
// arch is not refused here; build-controller, which knows its own cluster,
// is the backstop.
func SupportsBuildpacks(arch string) bool { return arch != ARM64 }
