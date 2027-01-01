package main

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/mcpaccess"
	paas "github.com/lon9/minerva/sdk/go"
	mcpadapter "github.com/lon9/minerva/services/mcp-adapter"
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

// toolServers is what one listener serves. It is built once and shared by every
// request: nothing in it belongs to a caller, whose token each RPC takes from
// its own context (ADR-0034 Decision 2).
type toolServers struct {
	readOnly  *mcp.Server
	readWrite *mcp.Server
	clients   []*paas.Client
}

func newToolServers(cfg config, audience protomcp.Audience) (*toolServers, error) {
	s := &toolServers{}
	cc, err := s.dial(cfg, audience)
	if err != nil {
		return nil, errors.Join(err, s.Close())
	}
	if s.readOnly, err = newToolServer(cc, audience, protomcp.ReadOnlyTools()); err == nil {
		s.readWrite, err = newToolServer(cc, audience)
	}
	if err != nil {
		return nil, errors.Join(err, s.Close())
	}
	return s, nil
}

// dial connects to the Control Plane as audience's tools need it.
func (s *toolServers) dial(cfg config, audience protomcp.Audience) (grpc.ClientConnInterface, error) {
	gateway, err := s.newClient(cfg.ControlPlaneEndpoint)
	if err != nil {
		return nil, fmt.Errorf("build paas.Client: %w", err)
	}
	if audience != protomcp.AudienceOperator {
		return gateway, nil
	}
	// IamPlatformAdminService (e.g. WhoAmI) is only ever registered for
	// AudienceOperator, and is reachable only through Traefik's internal-only
	// entryPoint (deploy/helm/traefik/dynamic/platform-admin-routers.yml,
	// ADR-0022) - never through ControlPlaneEndpoint's public Gateway, which
	// 404s on it. platformAdminRoutingConn splits RPCs between the two by
	// fully-qualified service name.
	platformAdmin, err := s.newClient(cfg.PlatformAdminEndpoint)
	if err != nil {
		return nil, fmt.Errorf("build platform-admin paas.Client: %w", err)
	}
	return &platformAdminRoutingConn{def: gateway, platformAdmin: platformAdmin}, nil
}

func (s *toolServers) newClient(endpoint string) (grpc.ClientConnInterface, error) {
	client, err := paas.NewClient(context.Background(),
		paas.WithEndpoint(endpoint),
		paas.WithTokenSource(callerTokenSource{}),
	)
	if err != nil {
		return nil, err
	}
	s.clients = append(s.clients, client)
	return client.Conn(), nil
}

func newToolServer(cc grpc.ClientConnInterface, audience protomcp.Audience, options ...protomcp.RegisterOption) (*mcp.Server, error) {
	server := mcp.NewServer(&mcp.Implementation{Name: "minerva-mcp-adapter", Version: "0.1.0"},
		&mcp.ServerOptions{Instructions: mcpadapter.Instructions(audience)})
	server.AddReceivingMiddleware(forwardRequestToken)
	if err := mcpadapter.RegisterAll(server, cc, audience, options...); err != nil {
		return nil, fmt.Errorf("register tools: %w", err)
	}
	return server, nil
}

// forScopes returns the server offering what a token with scopes may use.
func (s *toolServers) forScopes(scopes []string) *mcp.Server {
	if slices.Contains(scopes, mcpaccess.ScopeWrite) {
		return s.readWrite
	}
	return s.readOnly
}

// Close releases the Control Plane connections.
func (s *toolServers) Close() error {
	errs := make([]error, 0, len(s.clients))
	for _, client := range s.clients {
		errs = append(errs, client.Close())
	}
	return errors.Join(errs...)
}
