// Package aiplatform wraps the generated AiOperatorService gRPC stub
// (ai-service-design.md 5.2) with a 1:1, UX-free client: the Operator's own
// LLM credential (a single row, never used to resolve tenant requests).
// Responses never carry an API key; the key only travels in
// CreateCredentialInput / UpdateCredentialInput.
package aiplatform

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

// Client is operator.Client's AIPlatform field's type.
type Client struct {
	svc aiv1.AiOperatorServiceClient
}

// NewClient builds an aiplatform.Client on top of an already-dialed
// connection (operator.Client.Conn(), which has auth/interceptor plumbing
// already wired).
//
// The connection must reach AiOperatorService through Traefik's internal
// entryPoint (ForwardAuth-guarded); the is_operator guard depends on the
// trusted-caller headers ForwardAuth sets.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: aiv1.NewAiOperatorServiceClient(cc)}
}

// CreateCredentialInput holds CreateOperatorAiCredential's inputs.
type CreateCredentialInput struct {
	Provider   aiv1.AiProvider
	BaseURL    string
	APIKey     string
	FastModel  string
	SmartModel string
}

// UpdateCredentialInput holds UpdateOperatorAiCredential's inputs. An empty
// APIKey keeps the stored key.
type UpdateCredentialInput struct {
	ID         string
	BaseURL    string
	APIKey     string
	FastModel  string
	SmartModel string
	// ETag is the one read from the credential; a stale one fails with Aborted.
	ETag string
}

// CreateCredential stores the Operator credential after the server verifies
// it against the provider; a failed verification stores nothing.
func (c *Client) CreateCredential(ctx context.Context, in CreateCredentialInput) (*aiv1.AiCredential, error) {
	return c.svc.CreateOperatorAiCredential(ctx, &aiv1.CreateOperatorAiCredentialRequest{
		Provider:   in.Provider,
		BaseUrl:    in.BaseURL,
		ApiKey:     in.APIKey,
		FastModel:  in.FastModel,
		SmartModel: in.SmartModel,
	})
}

// UpdateCredential changes the credential; the server re-verifies when the
// key, base URL or models change.
func (c *Client) UpdateCredential(ctx context.Context, in UpdateCredentialInput) (*aiv1.AiCredential, error) {
	resource := &aiv1.AiCredential{BaseUrl: in.BaseURL, FastModel: in.FastModel, SmartModel: in.SmartModel, Etag: in.ETag}
	paths := []string{"base_url", "fast_model", "smart_model"}
	if in.APIKey != "" {
		resource.ApiKey = in.APIKey
		paths = append(paths, "api_key")
	}
	return c.svc.UpdateOperatorAiCredential(ctx, &aiv1.UpdateAiCredentialRequest{
		AiCredentialId: in.ID,
		Resource:       resource,
		UpdateMask:     &fieldmaskpb.FieldMask{Paths: paths},
	})
}

// DeleteCredential removes the credential and its encrypted key.
func (c *Client) DeleteCredential(ctx context.Context, id string) error {
	_, err := c.svc.DeleteOperatorAiCredential(ctx, &aiv1.DeleteAiCredentialRequest{AiCredentialId: id})
	return err
}

// SetCredentialEnabled stops or resumes the credential without deleting it.
func (c *Client) SetCredentialEnabled(ctx context.Context, id string, enabled bool) (*aiv1.AiCredential, error) {
	return c.svc.SetOperatorAiCredentialEnabled(ctx, &aiv1.SetAiCredentialEnabledRequest{AiCredentialId: id, Enabled: enabled})
}

// GetCredential returns the Operator credential (never its key); NotFound if
// none is registered.
func (c *Client) GetCredential(ctx context.Context) (*aiv1.AiCredential, error) {
	return c.svc.GetOperatorAiCredential(ctx, &aiv1.GetOperatorAiCredentialRequest{})
}

// VerifyCredential re-runs the provider check. A provider-side failure is
// reported in the returned credential's LastError, not as an error.
func (c *Client) VerifyCredential(ctx context.Context, id string) (*aiv1.AiCredential, error) {
	return c.svc.VerifyOperatorAiCredential(ctx, &aiv1.VerifyAiCredentialRequest{AiCredentialId: id})
}
