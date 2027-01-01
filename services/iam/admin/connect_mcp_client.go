package admin

import (
	"context"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mcpClientService interface {
	List(ctx context.Context, userID string) ([]repo.MCPClient, error)
	Delete(ctx context.Context, userID, clientID string) error
}

// WithMCPClients serves ListMcpClients and DeleteMcpClient (ADR-0165).
func WithMCPClients(service mcpClientService) ServerOption {
	return func(s *Server) { s.mcpClients = service }
}

// ListMcpClients returns the caller's own MCP clients. Both RPCs act on the
// caller alone, so they need no permission.
func (s *Server) ListMcpClients(ctx context.Context, req *iamv1.ListMcpClientsRequest) (*iamv1.ListMcpClientsResponse, error) {
	callerID, err := callerPrincipalID(ctx)
	if err != nil {
		return nil, err
	}
	if s.mcpClients == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "MCP clients are not configured")
	}
	clients, err := s.mcpClients.List(ctx, callerID)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*iamv1.McpClient, len(clients))
	for i, c := range clients {
		out[i] = &iamv1.McpClient{
			ClientId:    c.ClientID,
			Name:        c.Name,
			ConsentTime: timestampOrNil(c.ConsentedAt),
			LastUseTime: timestampOrNil(c.LastUsedAt),
		}
	}
	return &iamv1.ListMcpClientsResponse{McpClients: out}, nil
}

// DeleteMcpClient removes one of the caller's own MCP clients.
func (s *Server) DeleteMcpClient(ctx context.Context, req *iamv1.DeleteMcpClientRequest) (*iamv1.DeleteMcpClientResponse, error) {
	callerID, err := callerPrincipalID(ctx)
	if err != nil {
		return nil, err
	}
	if s.mcpClients == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "MCP clients are not configured")
	}
	clientID := req.GetClientId()
	if clientID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "client_id is required")
	}
	if err := s.mcpClients.Delete(ctx, callerID, clientID); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.DeleteMcpClientResponse{}, nil
}

func timestampOrNil(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}
