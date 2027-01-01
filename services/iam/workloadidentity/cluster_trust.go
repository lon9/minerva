package workloadidentity

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/pkg/clustertrust"
)

// ClusterTrust is the registered cluster whose key signed a token.
type ClusterTrust struct {
	ClusterID string
	Subject   string
}

// ClusterTrustChecker says whether IAM trusts the tokens a workload cluster
// issues, for the cluster's acceptance check (ADR-0147). It looks up no binding
// and no Project: a cluster that waits to be activated has neither.
type ClusterTrustChecker struct {
	verifier tokenVerifier
	clusters ClusterOfIssuer
}

// NewClusterTrustChecker verifies with the registry that the exchange and the
// image pull use, so it sees the clusters and keys they see.
func NewClusterTrustChecker(registry *IssuerRegistry) *ClusterTrustChecker {
	return &ClusterTrustChecker{verifier: NewMultiIssuerVerifier(registry, clustertrust.Audience), clusters: registry}
}

// Check verifies token. A token that is not accepted is ErrUnauthenticated,
// wrapped with the reason.
func (c *ClusterTrustChecker) Check(ctx context.Context, token string) (ClusterTrust, error) {
	verified, err := c.verifier.Verify(token)
	if err != nil {
		return ClusterTrust{}, fmt.Errorf("%w: %v", ErrUnauthenticated, err)
	}
	clusterID, err := c.clusters.ClusterForIssuer(ctx, verified.Issuer)
	if err != nil {
		return ClusterTrust{}, fmt.Errorf("workloadidentity: resolve cluster: %w", err)
	}
	return ClusterTrust{ClusterID: clusterID, Subject: verified.Subject}, nil
}
