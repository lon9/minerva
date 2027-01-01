package admin

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/workloadidentity"
)

// maxClusterTokenBytes bounds the token; a ServiceAccount token is 1-2 KiB.
const maxClusterTokenBytes = 16 << 10

// platformClusterTrust is the subset of
// *workloadidentity.ClusterTrustChecker CheckClusterTokenTrust needs.
type platformClusterTrust interface {
	Check(ctx context.Context, token string) (workloadidentity.ClusterTrust, error)
}

// CheckClusterTokenTrust says whether IAM accepts the signature and issuer of a
// workload cluster's token, for its acceptance check (ADR-0147). An Operator or
// the cluster automation asks, and runs the cluster, so a refusal carries its
// reason. The token is never logged.
func (s *PlatformServer) CheckClusterTokenTrust(ctx context.Context, req *iamv1.CheckClusterTokenTrustRequest) (*iamv1.CheckClusterTokenTrustResponse, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if s.clusterTrust == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "CheckClusterTokenTrust is unavailable: workload identity is not configured")
	}
	token := req.GetToken()
	if token == "" || len(token) > maxClusterTokenBytes {
		return nil, connect.NewError(connect.CodeInvalidArgument, "admin: check cluster token trust: token must hold 1 to 16384 bytes")
	}
	trust, err := s.clusterTrust.Check(ctx, token)
	if errors.Is(err, workloadidentity.ErrUnauthenticated) {
		// Not Unauthenticated: that says the caller's own credential was refused.
		return nil, connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	}
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.CheckClusterTokenTrustResponse{ClusterId: trust.ClusterID, Subject: trust.Subject}, nil
}
