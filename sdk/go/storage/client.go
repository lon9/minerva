// Package storage wraps the generated StorageService gRPC stub
// (docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
// (cli/pkg/storage) is the only place that layer of judgment belongs.
package storage

import (
	"google.golang.org/grpc"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// Client is the design doc 8 章 paas.Client.Storage field's type.
type Client struct {
	svc storagev1.StorageServiceClient
}

// NewClient builds a storage.Client on top of an already-dialed connection
// (paas.Client.Conn(), which has auth/interceptor plumbing already wired -
// design doc 3-4 章). Callers never construct the generated stub client
// themselves.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: storagev1.NewStorageServiceClient(cc)}
}
