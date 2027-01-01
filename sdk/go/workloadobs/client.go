// Package workloadobs wraps the generated WorkloadObservabilityService gRPC
// stub (docs/design/cli-sdk-design.md 8.2 章, workload-observability-design.md) with
// a UX-free client: no output formatting and no defaults beyond what the
// server applies. Logs are exposed as a lazy iterator over the server stream;
// metrics return the fixed series' points. The minerva CLI
// (cli/pkg/workloadobs) is the only place that layer of judgment belongs.
package workloadobs

import (
	"google.golang.org/grpc"

	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
)

// Client is the design doc 8 章 paas.Client.WorkloadObs field's type.
type Client struct {
	svc workloadobsv1.WorkloadObservabilityServiceClient
}

// NewClient builds a workloadobs.Client on top of an already-dialed
// connection (paas.Client.Conn(), which has auth/interceptor plumbing
// already wired - design doc 3-4 章). Callers never construct the generated
// stub client themselves.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: workloadobsv1.NewWorkloadObservabilityServiceClient(cc)}
}
