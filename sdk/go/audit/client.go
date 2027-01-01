// Package audit wraps the generated AuditService gRPC stub
// (docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List* pagination hidden behind sdk/go/internal/paging iterators. The
// minerva CLI (cli/pkg/audit) is the only place that layer of judgment
// belongs. It never talks to AuditIngestService (internal-only, no CLI/SDK
// surface, audit-log-design.md 5 章) or AuditPlatformAdminService (Operator or trusted system service,
// exposed via cli-operator instead).
package audit

import (
	"google.golang.org/grpc"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// Client is the design doc 8 章 paas.Client.Audit field's type.
type Client struct {
	svc auditv1.AuditServiceClient
}

// NewClient builds an audit.Client on top of an already-dialed connection
// (paas.Client.Conn(), which has auth/interceptor plumbing already wired -
// design doc 3-4 章). Callers never construct the generated stub client
// themselves.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: auditv1.NewAuditServiceClient(cc)}
}
