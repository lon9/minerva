// Package metering wraps the generated MeteringService gRPC stub
// (docs/design/cli-sdk-design.md 8.2 章, metering-service-design.md 6.1) with a
// UX-free client: no output formatting, no unit conversion and no defaults
// beyond what the server applies. Quantities stay in the base unit the server
// returns; the minerva CLI (cli/pkg/metering) is where display conversion
// belongs.
package metering

import (
	"google.golang.org/grpc"

	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

// Client is the design doc 8 章 paas.Client.Metering field's type.
type Client struct {
	svc meteringv1.MeteringServiceClient
}

// NewClient builds a metering.Client on top of an already-dialed connection
// (paas.Client.Conn(), which has auth/interceptor plumbing already wired -
// design doc 3-4 章). Callers never construct the generated stub client
// themselves.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: meteringv1.NewMeteringServiceClient(cc)}
}
