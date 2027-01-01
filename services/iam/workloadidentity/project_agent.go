package workloadidentity

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrEnvironmentNotFound means no Environment has the given id (deleted or
// never existed).
var ErrEnvironmentNotFound = errors.New("workloadidentity: environment not found")

const (
	serviceAccountSubjectPrefix = "system:serviceaccount:"
	projectAgentPrincipalPrefix = "project-agent:"
)

// environmentNamespace matches the Namespace the Orchestrator allocates for an
// Environment: env-<lowercase UUID> (ADR-0132 Decision 4).
var environmentNamespace = regexp.MustCompile(`^env-([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)

// EnvironmentPlacement is the Project an Environment belongs to and the
// workload cluster that Project is placed on.
type EnvironmentPlacement struct {
	ProjectID string
	ClusterID string
}

// EnvironmentLookup resolves an Environment id to its placement. It returns
// ErrEnvironmentNotFound when the Environment does not exist.
type EnvironmentLookup interface {
	LookupEnvironment(ctx context.Context, environmentID string) (EnvironmentPlacement, error)
}

// ClusterOfIssuer maps a token issuer to the registered cluster id, or an
// error wrapping ErrUnknownCluster.
type ClusterOfIssuer interface {
	ClusterForIssuer(ctx context.Context, issuer string) (string, error)
}

// ProjectAgent is the Project-scoped principal derived from a verified Pod
// token (ADR-0132). It holds no credential and exists only as the result of
// Resolve; it must never be accepted as a bearer.
type ProjectAgent struct {
	ProjectID      string
	ClusterID      string
	Namespace      string
	ServiceAccount string
}

// Principal is the IAM principal string used in CheckPermission.
func (a ProjectAgent) Principal() string { return projectAgentPrincipalPrefix + a.ProjectID }

// ProjectAgentResolver derives a ProjectAgent from a Pod's ServiceAccount
// token. Caller-attributable failures return ErrUnauthenticated; upstream
// failures are returned wrapped and never as ErrUnauthenticated.
type ProjectAgentResolver struct {
	verifier tokenVerifier
	clusters ClusterOfIssuer
	envs     EnvironmentLookup
}

func NewProjectAgentResolver(verifier tokenVerifier, clusters ClusterOfIssuer, envs EnvironmentLookup) *ProjectAgentResolver {
	return &ProjectAgentResolver{verifier: verifier, clusters: clusters, envs: envs}
}

// Resolve verifies token and returns the Project agent for the Namespace it
// names, provided the token's cluster is the cluster that Project is placed on.
func (r *ProjectAgentResolver) Resolve(ctx context.Context, token string) (ProjectAgent, error) {
	verified, err := r.verifier.Verify(token)
	if err != nil {
		return ProjectAgent{}, fmt.Errorf("%w: %v", ErrUnauthenticated, err)
	}
	namespace, serviceAccount, envID, ok := parseEnvironmentSubject(verified.Subject)
	if !ok {
		return ProjectAgent{}, fmt.Errorf("%w: subject is not an environment service account", ErrUnauthenticated)
	}

	tokenCluster, err := r.clusters.ClusterForIssuer(ctx, verified.Issuer)
	if errors.Is(err, ErrUnknownCluster) {
		return ProjectAgent{}, fmt.Errorf("%w: unknown issuer", ErrUnauthenticated)
	}
	if err != nil {
		return ProjectAgent{}, fmt.Errorf("workloadidentity: resolve cluster: %w", err)
	}

	placement, err := r.envs.LookupEnvironment(ctx, envID)
	if errors.Is(err, ErrEnvironmentNotFound) {
		return ProjectAgent{}, fmt.Errorf("%w: unknown environment", ErrUnauthenticated)
	}
	if err != nil {
		return ProjectAgent{}, fmt.Errorf("workloadidentity: look up environment: %w", err)
	}
	if placement.ClusterID != tokenCluster {
		return ProjectAgent{}, fmt.Errorf("%w: environment is not placed on the token's cluster", ErrUnauthenticated)
	}
	return ProjectAgent{ProjectID: placement.ProjectID, ClusterID: tokenCluster, Namespace: namespace, ServiceAccount: serviceAccount}, nil
}

// parseEnvironmentSubject splits system:serviceaccount:<ns>:<sa> and accepts
// only env-<uuid> namespaces.
func parseEnvironmentSubject(subject string) (namespace, serviceAccount, environmentID string, ok bool) {
	rest, found := strings.CutPrefix(subject, serviceAccountSubjectPrefix)
	if !found {
		return "", "", "", false
	}
	parts := strings.Split(rest, ":")
	if len(parts) != 2 || parts[1] == "" {
		return "", "", "", false
	}
	m := environmentNamespace.FindStringSubmatch(parts[0])
	if m == nil {
		return "", "", "", false
	}
	return parts[0], parts[1], m[1], true
}
