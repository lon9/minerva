// Package ai wraps the generated AiService gRPC stub (ai-service-design.md
// 5.1) with a UX-free client: no output formatting and no defaults beyond what
// the server applies. Responses never carry an API key; the key only travels
// in CreateCredentialInput / UpdateCredentialInput.
package ai

import (
	"google.golang.org/grpc"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

// Client is the design doc 8 章 paas.Client.AI field's type.
type Client struct {
	svc aiv1.AiServiceClient
}

// NewClient builds an ai.Client on top of an already-dialed connection
// (paas.Client.Conn(), which has auth/interceptor plumbing already wired).
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: aiv1.NewAiServiceClient(cc)}
}
