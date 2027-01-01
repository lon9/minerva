package registry

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// ProjectAgentUsername is the fixed Basic username under which the password is
// a Pod's ServiceAccount token presented by the kubelet credential provider
// (ADR-0132 Decision 1). It is only recognised when ProjectAgents is wired.
const ProjectAgentUsername = "project-agent-token"

// ErrProjectAgentRejected reports a Pod token IAM checked and refused (bad
// signature, audience, namespace or cluster). Anything else a
// ProjectAgentResolver returns is an infrastructure failure.
var ErrProjectAgentRejected = errors.New("registry: pod token rejected")

// ProjectAgent is the identity IAM derived from a verified Pod token. Namespace
// and ServiceAccount say where it came from, for the audit log (ADR-0132 6).
type ProjectAgent struct {
	// Principal is project-agent:<project_id>, passed to CheckPermission as is.
	Principal      string
	ProjectID      string
	ClusterID      string
	Namespace      string
	ServiceAccount string
}

// ProjectAgentResolver turns a Pod's ServiceAccount token into a ProjectAgent.
type ProjectAgentResolver interface {
	ResolveProjectAgent(ctx context.Context, token string) (ProjectAgent, error)
}

// resolveClient is the subset of IamPlatformAdminService's client needed here.
type resolveClient interface {
	ResolveProjectAgent(ctx context.Context, in *iamv1.ResolveProjectAgentRequest, opts ...grpc.CallOption) (*iamv1.ResolveProjectAgentResponse, error)
}

// IAMProjectAgentResolver asks IAM; registry-admin never verifies the token
// itself (ADR-0132 2).
type IAMProjectAgentResolver struct{ client resolveClient }

var _ ProjectAgentResolver = (*IAMProjectAgentResolver)(nil)

func NewIAMProjectAgentResolver(client resolveClient) *IAMProjectAgentResolver {
	return &IAMProjectAgentResolver{client: client}
}

func (r *IAMProjectAgentResolver) ResolveProjectAgent(ctx context.Context, token string) (ProjectAgent, error) {
	resp, err := r.client.ResolveProjectAgent(ctx, &iamv1.ResolveProjectAgentRequest{Token: token})
	if err != nil {
		switch status.Code(err) {
		case codes.Unauthenticated, codes.InvalidArgument:
			return ProjectAgent{}, ErrProjectAgentRejected
		default:
			// Includes PermissionDenied: it means registry-admin itself is not
			// a trusted system service, which is a deployment fault, not a bad token.
			return ProjectAgent{}, fmt.Errorf("resolve project agent: %w", err)
		}
	}
	if resp.GetPrincipal() == "" {
		return ProjectAgent{}, errors.New("resolve project agent: IAM returned an empty principal")
	}
	return ProjectAgent{
		Principal: resp.GetPrincipal(), ProjectID: resp.GetProjectId(), ClusterID: resp.GetClusterId(),
		Namespace: resp.GetNamespace(), ServiceAccount: resp.GetServiceAccount(),
	}, nil
}
