package verify

import (
	"context"
	"fmt"
	"strings"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/pkg/clustertrust"
)

// checkTrust checks that IAM trusts the tokens the cluster issues, which the
// token exchange of its workloads and their image pulls need. It sends IAM a
// token of the cluster's default ServiceAccount, of an audience that nothing
// else accepts. It does not exchange it and pulls no image: both need a Project
// placed on the cluster, which a cluster waiting to be activated has none of.
// target is nil unless composition.cluster passed.
func checkTrust(ctx context.Context, clusterID string, target *Target, opts Options, deps Deps) preflight.Check {
	check := preflight.Check{Name: "identity.trust", Status: preflight.StatusFail}
	if target == nil {
		check.Detail = "not checked: composition.cluster failed"
		return check
	}
	waiting, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	token, err := preflight.RequestToken(waiting, target.Kube, audienceNamespace, audienceServiceAccount,
		clustertrust.Audience)
	if err != nil {
		check.Detail = strings.ReplaceAll(err.Error(), "\n", "; ")
		return check
	}
	want := "system:serviceaccount:" + audienceNamespace + ":" + audienceServiceAccount
	// iam-admin may not have read the new cluster's registration yet.
	err = WaitFor(waiting, opts.Interval, func(ctx context.Context) error {
		answer, err := deps.ClusterTokenTrust(ctx, token)
		switch {
		case err != nil:
			return fmt.Errorf("IAM does not accept the cluster's token: %w", err)
		case answer.GetClusterId() != clusterID:
			return fmt.Errorf("IAM takes the cluster's token for the cluster %q: the issuer is registered for it",
				answer.GetClusterId())
		case answer.GetSubject() != want:
			return fmt.Errorf("IAM reads the subject %q from the token, not %q", answer.GetSubject(), want)
		}
		return nil
	})
	if err != nil {
		check.Detail = strings.ReplaceAll(err.Error(), "\n", "; ")
		return check
	}
	check.Status = preflight.StatusPass
	check.Detail = fmt.Sprintf("IAM accepts the signature and issuer of the cluster's token and takes it for %s; no binding "+
		"is exchanged and no image is pulled, which need a Project on the cluster: check both after activating", clusterID)
	return check
}
