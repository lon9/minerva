// Package registry wraps the generated RegistryService gRPC stub
// (docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting. docker push/pull do not go
// through this package; they use the registry's /token endpoint. The minerva
// CLI (cli/pkg/registry) is the only place that layer of judgment belongs.
package registry

import (
	"google.golang.org/grpc"

	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
)

// Client is the design doc 8 章 paas.Client.Registry field's type.
type Client struct {
	svc registryv1.RegistryServiceClient
}

// NewClient builds a registry.Client on top of an already-dialed connection
// (paas.Client.Conn(), which has auth/interceptor plumbing already wired -
// design doc 3-4 章). Callers never construct the generated stub client
// themselves.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: registryv1.NewRegistryServiceClient(cc)}
}
