package verify

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// The audience check signs in as a ServiceAccount of the Platform that has no
// rights in a workload cluster: workload-rbac binds nothing to it. Whoever is
// given the token can do nothing with it in the new cluster, and the
// authentication configuration that join and oidc-trust set up looks at the
// issuer and the audience only, so the answer is the one a token of an admin
// service would get.
const (
	audienceNamespace      = "default"
	audienceServiceAccount = "default"
)

// checkAudience checks that no other cluster accepts what the Platform sends
// the new one, so that one of them cannot replay it there (ADR-0147 section
// 5). The others are the Platform's apiserver and every other registered
// cluster, at the address and by the CA the values directory records. Only an
// apiserver that answers 401 has refused the token. target is nil unless
// composition.cluster passed.
func checkAudience(ctx context.Context, cfg clusterconfig.Config, target *Target,
	registered []*projectv1.ClusterInfo, opts Options, deps Deps) preflight.Check {
	check := preflight.Check{Name: "identity.audience", Status: preflight.StatusFail}
	if target == nil {
		check.Detail = "not checked: composition.cluster failed"
		return check
	}
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	detail, err := refusedElsewhere(bounded, cfg, *target, registered, opts, deps)
	if err != nil {
		check.Detail = strings.ReplaceAll(err.Error(), "\n", "; ")
		return check
	}
	check.Status, check.Detail = preflight.StatusPass, detail
	return check
}

func refusedElsewhere(ctx context.Context, cfg clusterconfig.Config, target Target,
	registered []*projectv1.ClusterInfo, opts Options, deps Deps) (string, error) {
	// Read first: without every other cluster there is nothing to conclude, and
	// no token needs to exist.
	inventory, err := clustervalues.LoadInventory(cfg.ValuesDir, registered, cfg.ID)
	if err != nil {
		return "", err
	}
	platform, err := deps.Platform()
	if err != nil {
		return "", fmt.Errorf("connect to the Platform cluster: %w", err)
	}
	audience := opts.AudiencePrefix + "-" + cfg.ID
	token, err := preflight.RequestToken(ctx, platform, audienceNamespace, audienceServiceAccount, audience)
	if err != nil {
		return "", err
	}

	// The refusals say something only if the token is a good one.
	want := preflight.PlatformUsername(audienceNamespace, audienceServiceAccount)
	username, err := target.UsernameOfToken(ctx, token)
	if err != nil {
		return "", fmt.Errorf("%s must accept the token for audience %s: %w", cfg.ID, audience, err)
	}
	if username != want {
		return "", fmt.Errorf("%s takes the token as user %s, not %s", cfg.ID, username, want)
	}

	var problems []error
	refusedBy := func(who string, present func() (string, error)) {
		switch username, err := present(); {
		case err == nil:
			problems = append(problems, fmt.Errorf("%s accepts the token for audience %s as user %s", who, audience, username))
		case !apierrors.IsUnauthorized(err):
			problems = append(problems, fmt.Errorf("%s could not be checked: %w", who, err))
		}
	}
	refusedBy("the Platform", func() (string, error) { return deps.PlatformUsernameOfToken(ctx, token) })
	others := slices.DeleteFunc(slices.Sorted(maps.Keys(inventory.Clusters)),
		func(id string) bool { return id == cfg.ID })
	for _, id := range others {
		connection := inventory.Clusters[id]
		refusedBy(id, func() (string, error) {
			return deps.UsernameAt(ctx, connection.APIServerURL, connection.CAData, token)
		})
	}
	if len(problems) > 0 {
		return "", errors.Join(problems...)
	}
	return fmt.Sprintf("%s accepts the token for audience %s, and the Platform and %d other workload cluster(s) refuse it",
		cfg.ID, audience, len(others)), nil
}
