// Package project wraps the generated ProjectService gRPC stub
// (docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List* pagination hidden behind sdk/go/internal/paging iterators. The
// minerva CLI (cli/pkg/project) is the only place that layer of
// judgment belongs.
package project

import (
	"google.golang.org/grpc"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// Client is the design doc 8 章 paas.Client.Project field's type.
type Client struct {
	svc projectv1.ProjectServiceClient
}

// NewClient builds a project.Client on top of an already-dialed connection
// (paas.Client.Conn(), which has auth/interceptor plumbing already wired -
// design doc 3-4 章). Callers never construct the generated stub client
// themselves.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: projectv1.NewProjectServiceClient(cc)}
}
