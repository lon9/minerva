// Package iam wraps the generated IamAdminService/IamAuthzService gRPC
// stubs (docs/design/cli-sdk-design.md 8.1 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List* pagination hidden behind sdk/go/internal/paging iterators. The
// minerva CLI (cli/pkg/iam) is the only place that layer of judgment
// belongs.
package iam

import (
	"google.golang.org/grpc"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// Client is the design doc 8 章 paas.Client.IAM field's type.
type Client struct {
	admin iamv1.IamAdminServiceClient
	authz iamv1.IamAuthzServiceClient
}

// NewClient builds an iam.Client on top of an already-dialed connection
// (paas.Client.Conn(), which has auth/interceptor plumbing already wired -
// design doc 3-4 章). Callers never construct the generated stub clients
// themselves.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{
		admin: iamv1.NewIamAdminServiceClient(cc),
		authz: iamv1.NewIamAuthzServiceClient(cc),
	}
}
