package admin

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// maxRevokedMCPQuery bounds one CheckRevokedMcpClients request.
const maxRevokedMCPQuery = 500

type platformRevokedMCPClients interface {
	ListRevoked(ctx context.Context) ([]repo.RevokedMCPClient, error)
}

// WithPlatformRevokedMCPClients serves CheckRevokedMcpClients (ADR-0169).
func WithPlatformRevokedMCPClients(clients platformRevokedMCPClients) PlatformServerOption {
	return func(s *PlatformServer) { s.revokedMCPClients = clients }
}

// CheckRevokedMcpClients returns which of the given clients their User removed,
// for Project Service to close the Tasks they created.
func (s *PlatformServer) CheckRevokedMcpClients(ctx context.Context, req *iamv1.CheckRevokedMcpClientsRequest) (*iamv1.CheckRevokedMcpClientsResponse, error) {
	if _, err := s.requireTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if s.revokedMCPClients == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "MCP clients are not configured")
	}
	asked := req.GetClients()
	if len(asked) > maxRevokedMCPQuery {
		return nil, connect.NewError(connect.CodeInvalidArgument, "at most 500 clients per request")
	}
	revoked, err := s.revokedMCPClients.ListRevoked(ctx)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	set := make(map[repo.RevokedMCPClient]bool, len(revoked))
	for _, r := range revoked {
		set[r] = true
	}
	resp := &iamv1.CheckRevokedMcpClientsResponse{}
	for _, c := range asked {
		if set[repo.RevokedMCPClient{UserID: c.GetUserId(), ClientID: c.GetClientId()}] {
			resp.Revoked = append(resp.Revoked, c)
		}
	}
	return resp, nil
}
