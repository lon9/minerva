// Package storageplatform wraps the generated StoragePlatformAdminService gRPC
// stub (ADR-0092) with a 1:1, UX-free client for the trusted-system-service-only
// internal-bucket and tenant-bucket read-credential RPCs. Operators reach it through operator.Client; cli-operator
// owns how commands present it.
package storageplatform

import (
	"google.golang.org/grpc"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// Client is operator.Client's StoragePlatform field's type.
type Client struct {
	admin storagev1.StoragePlatformAdminServiceClient
}

// NewClient builds a storageplatform.Client on top of an already-dialed
// connection (operator.Client.Conn()). The connection must reach
// StoragePlatformAdminService through Traefik's internal entryPoint
// (ForwardAuth-guarded).
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{admin: storagev1.NewStoragePlatformAdminServiceClient(cc)}
}
