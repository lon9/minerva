package admin

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/workloadidentity"
)

// platformProjectAgents is the subset of *workloadidentity.ProjectAgentResolver
// ResolveProjectAgent needs.
type platformProjectAgents interface {
	Resolve(ctx context.Context, token string) (workloadidentity.ProjectAgent, error)
}

// ResolveProjectAgent verifies a Pod's ServiceAccount token (presented by the
// kubelet credential provider for an image pull) and returns the Project agent
// principal derived from it (ADR-0132). Guarded by requireTrustedSystemService:
// only registry-admin asks. The token is never logged, and a rejection says
// nothing about why, so the response is no oracle for which Namespaces exist.
func (s *PlatformServer) ResolveProjectAgent(ctx context.Context, req *iamv1.ResolveProjectAgentRequest) (*iamv1.ResolveProjectAgentResponse, error) {
	if _, err := s.requireTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if s.projectAgents == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "ResolveProjectAgent is unavailable: workload identity is not configured")
	}
	if req.GetToken() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "admin: resolve project agent: token must not be empty")
	}
	agent, err := s.projectAgents.Resolve(ctx, req.GetToken())
	if errors.Is(err, workloadidentity.ErrUnauthenticated) {
		return nil, connect.NewError(connect.CodeUnauthenticated, "token rejected")
	}
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.ResolveProjectAgentResponse{
		Principal:      agent.Principal(),
		ProjectId:      agent.ProjectID,
		ClusterId:      agent.ClusterID,
		Namespace:      agent.Namespace,
		ServiceAccount: agent.ServiceAccount,
	}, nil
}
