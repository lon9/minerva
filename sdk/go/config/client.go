// Package config wraps the generated ConfigService gRPC stub
// (docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
// (cli/pkg/configrevision) is the only place that layer of judgment belongs.
package config

import (
	"google.golang.org/grpc"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
)

// Client is the design doc 8 章 paas.Client.Config field's type.
type Client struct {
	svc configv1.ConfigServiceClient
}

// NewClient builds a config.Client on top of an already-dialed connection
// (paas.Client.Conn(), which has auth/interceptor plumbing already wired -
// design doc 3-4 章). Callers never construct the generated stub client
// themselves.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: configv1.NewConfigServiceClient(cc)}
}
