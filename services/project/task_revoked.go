package project

import (
	"context"
	"fmt"

	"google.golang.org/grpc"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// revokedAgentsBatch is the most clients IAM takes in one request.
const revokedAgentsBatch = 500

// UserClient is one User's MCP client, which is what an agent is (ADR-0169).
type UserClient struct {
	UserID   string
	ClientID string
}

// revokedAgents returns which of the given agents their Users removed.
type revokedAgents interface {
	Revoked(ctx context.Context, clients []UserClient) ([]UserClient, error)
}

// closeRemovedAgentsTasks closes the open Tasks created by an agent its User
// removed. Closing a Task closes the Tasks below it.
func (s *TaskSweeper) closeRemovedAgentsTasks(ctx context.Context) error {
	if s.Agents == nil {
		return nil
	}
	tasks, err := s.Tasks.ListActiveWithClient(ctx)
	if err != nil {
		return fmt.Errorf("project: list agents' tasks: %w", err)
	}
	seen := make(map[UserClient]bool, len(tasks))
	var agents []UserClient
	for _, t := range tasks {
		if agent := (UserClient{UserID: t.CreatedBy, ClientID: t.ClientID}); !seen[agent] {
			seen[agent] = true
			agents = append(agents, agent)
		}
	}
	if len(agents) == 0 {
		return nil
	}
	revoked, err := s.Agents.Revoked(ctx, agents)
	if err != nil {
		return fmt.Errorf("project: check removed agents: %w", err)
	}
	removed := make(map[UserClient]bool, len(revoked))
	for _, agent := range revoked {
		removed[agent] = true
	}
	for _, t := range tasks {
		if !removed[UserClient{UserID: t.CreatedBy, ClientID: t.ClientID}] {
			continue
		}
		if err := s.Tasks.BeginClose(ctx, t.ID); err != nil {
			return fmt.Errorf("project: close task %s of a removed agent: %w", t.ID, err)
		}
		s.record(ctx, t.ProjectID, auditActionTaskAgentRemoved, auditResourceTask, t.ID)
	}
	return nil
}

type iamRevokedClients interface {
	CheckRevokedMcpClients(ctx context.Context, in *iamv1.CheckRevokedMcpClientsRequest, opts ...grpc.CallOption) (*iamv1.CheckRevokedMcpClientsResponse, error)
}

// IAMRevokedAgents asks IAM which agents were removed.
type IAMRevokedAgents struct {
	client iamRevokedClients
}

func NewIAMRevokedAgents(client iamRevokedClients) *IAMRevokedAgents {
	return &IAMRevokedAgents{client: client}
}

func (a *IAMRevokedAgents) Revoked(ctx context.Context, clients []UserClient) ([]UserClient, error) {
	var revoked []UserClient
	for start := 0; start < len(clients); start += revokedAgentsBatch {
		req := &iamv1.CheckRevokedMcpClientsRequest{}
		for _, c := range clients[start:min(start+revokedAgentsBatch, len(clients))] {
			req.Clients = append(req.Clients, &iamv1.UserMcpClient{UserId: c.UserID, ClientId: c.ClientID})
		}
		resp, err := a.client.CheckRevokedMcpClients(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("project: check removed MCP clients: %w", err)
		}
		for _, c := range resp.GetRevoked() {
			revoked = append(revoked, UserClient{UserID: c.GetUserId(), ClientID: c.GetClientId()})
		}
	}
	return revoked, nil
}
