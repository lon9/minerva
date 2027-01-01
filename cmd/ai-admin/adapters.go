package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/services/ai/mcpclient"

	"go.opentelemetry.io/otel"

	"github.com/lon9/minerva/db/airepo"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lon9/minerva/pkg/llm"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	paas "github.com/lon9/minerva/sdk/go"
	"github.com/lon9/minerva/sdk/go/manifest"
	"github.com/lon9/minerva/services/ai"
	mcpadapter "github.com/lon9/minerva/services/mcp-adapter"
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

// organizationRoles resolves a principal's Organization role through
// OrganizationPlatformAdminService.CheckMembership. A non-member yields "".
type organizationRoles struct {
	client organizationv1.OrganizationPlatformAdminServiceClient
}

var _ ai.OrganizationRoles = organizationRoles{}

func (o organizationRoles) OrganizationRole(ctx context.Context, organizationID, principalID string) (string, error) {
	resp, err := o.client.CheckMembership(ctx, &organizationv1.CheckMembershipRequest{
		OrganizationId: organizationID, PrincipalId: principalID,
	})
	if err != nil {
		return "", fmt.Errorf("check organization membership: %w", err)
	}
	if !resp.GetIsMember() {
		return "", nil
	}
	return resp.GetRole(), nil
}

// purgeStore is the part of airepo.CredentialRepository projectPurger needs.
type purgeStore interface {
	GetByScope(ctx context.Context, scope, scopeID string) (airepo.Credential, error)
	Delete(ctx context.Context, id string) error
}

// projectPurger removes a deleted Project's credential (ADR-0029
// OnProjectDeleted). It is idempotent.
type projectPurger struct {
	store purgeStore
}

var _ ai.ProjectPurger = projectPurger{}

func (p projectPurger) PurgeProject(ctx context.Context, projectID string) error {
	row, err := p.store.GetByScope(ctx, airepo.ScopeProject, projectID)
	if errors.Is(err, airepo.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find project credential: %w", err)
	}
	if err := p.store.Delete(ctx, row.ID); err != nil && !errors.Is(err, airepo.ErrNotFound) {
		return fmt.Errorf("delete project credential: %w", err)
	}
	return nil
}

// llmVerifier probes a credential with one minimal request through pkg/llm.
// The guarded HTTP client re-checks the endpoint at connection time (DNS
// rebinding, redirects), which the save-time EndpointPolicy cannot.
type llmVerifier struct {
	allowInsecure bool
}

var _ ai.Verifier = llmVerifier{}

func (v llmVerifier) Verify(ctx context.Context, t ai.VerifyTarget) error {
	client, err := llm.New(t.Provider, llm.Config{
		BaseURL:    t.BaseURL,
		APIKey:     t.APIKey,
		HTTPClient: llm.NewHTTPClient(llm.HTTPOptions{AllowInsecure: v.allowInsecure}),
	})
	if err != nil {
		return err
	}
	// Resolved per call so the instruments bind to the MeterProvider that
	// observability.Init installed; the SDK de-duplicates identical instruments.
	return llm.Ping(ctx, llm.WithMetrics(client, t.Provider, otel.Meter(llm.MeterName)), t.Model)
}

// llmFactory builds provider clients through the guarded HTTP client, with
// request metrics.
type llmFactory struct {
	allowInsecure bool
}

var _ ai.LLMFactory = llmFactory{}

func (f llmFactory) NewClient(provider, baseURL, apiKey string) (llm.Client, error) {
	client, err := llm.New(provider, llm.Config{
		BaseURL:    baseURL,
		APIKey:     apiKey,
		HTTPClient: llm.NewHTTPClient(llm.HTTPOptions{AllowInsecure: f.allowInsecure}),
	})
	if err != nil {
		return nil, err
	}
	return llm.WithMetrics(client, provider, otel.Meter(llm.MeterName)), nil
}

// toolConnector runs the MCP tools in this process for one caller: the same
// definitions mcp-adapter publishes, calling the public gateway with the
// caller's own token.
type toolConnector struct{ host string }

var _ ai.ToolConnector = toolConnector{}

func (c toolConnector) Connect(ctx context.Context, token string, allow []string) (ai.ToolSession, error) {
	client, err := paas.NewClient(ctx, paas.WithEndpoint(c.host), paas.WithStaticToken(token))
	if err != nil {
		return nil, fmt.Errorf("dial gateway: %w", err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "minerva-ai-tools", Version: "0.1.0"}, nil)
	if err := mcpadapter.RegisterAll(server, client.Conn(), protomcp.AudienceTenant); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("register tools: %w", err)
	}
	return mcpclient.Connect(ctx, mcpclient.Config{Server: server, Allow: allow, Release: client.Close})
}

// gatewayBackends reads the control plane through the public gateway with the
// caller's own token, for validating a designed manifest. It builds only the
// read side (Lookup and Finder); nothing here can write.
type gatewayBackends struct{ host string }

var _ ai.ManifestBackends = gatewayBackends{}

func (g gatewayBackends) ForToken(ctx context.Context, token string) (manifest.Lookup, manifest.Finder, func(), error) {
	c, err := paas.NewClient(ctx, paas.WithEndpoint(g.host), paas.WithStaticToken(token))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("dial gateway: %w", err)
	}
	finder := manifest.ClientFinder{
		Project: c.Project, Application: c.Application, Function: c.Function, Database: c.Database, KV: c.KV,
		PubSub: c.PubSub, Storage: c.Storage, Routing: c.Routing, Config: c.Config, Secret: c.Secret, Build: c.Build, Release: c.Release,
		Workspace: c.Workspace,
	}
	return manifest.ProjectLookup{Client: c.Project}, finder, func() { _ = c.Close() }, nil
}
