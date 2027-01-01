// Package githubcred finds github-app GitCredentials across the workload
// clusters by the labels they carry (ADR-0121). application-admin uses it to
// refuse unlinking an installation that is still in use; application-webhook
// uses it to turn a push event into the credentials, and so the Applications,
// it concerns.
package githubcred

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/usagesource"
)

// ClusterSource is the part of kubeclient.Registry the Finder needs.
type ClusterSource interface {
	ClusterIDs() []string
	Client(clusterID string) (client.Client, error)
}

// Credential is a github-app GitCredential and the cluster it lives on.
type Credential struct {
	ClusterID  string
	Credential paasv1beta1.GitCredential
}

// Finder lists github-app credentials from every workload cluster. A cluster
// that cannot be asked fails the whole lookup: a "none found" answer would
// otherwise let an installation in use be unlinked.
type Finder struct{ clusters ClusterSource }

// NewFinder wires a Finder over the workload clusters.
func NewFinder(clusters ClusterSource) *Finder { return &Finder{clusters: clusters} }

// ByInstallation returns every credential that uses the installation.
func (f *Finder) ByInstallation(ctx context.Context, installationID int64) ([]Credential, error) {
	return f.list(ctx, client.MatchingLabels{paasv1beta1.LabelGitHubInstallationID: strconv.FormatInt(installationID, 10)})
}

// ByRepository returns every credential for one repository of the installation.
func (f *Finder) ByRepository(ctx context.Context, installationID, repositoryID int64) ([]Credential, error) {
	return f.list(ctx, client.MatchingLabels{
		paasv1beta1.LabelGitHubInstallationID: strconv.FormatInt(installationID, 10),
		paasv1beta1.LabelGitHubRepositoryID:   strconv.FormatInt(repositoryID, 10),
	})
}

// clusterTimeout bounds the read of one cluster so a hung one fails the lookup
// instead of stalling it.
const clusterTimeout = 30 * time.Second

func (f *Finder) list(ctx context.Context, selector client.MatchingLabels) ([]Credential, error) {
	found := map[string][]Credential{}
	var mu sync.Mutex
	results := usagesource.ForEachCluster(ctx, f.clusters.ClusterIDs(), clusterTimeout, 0, func(ctx context.Context, id string) error {
		c, err := f.clusters.Client(id)
		if err != nil {
			return fmt.Errorf("githubcred: cluster %q: %w", id, err)
		}
		var list paasv1beta1.GitCredentialList
		if err := c.List(ctx, &list, selector); err != nil {
			return fmt.Errorf("githubcred: list credentials on cluster %q: %w", id, err)
		}
		var creds []Credential
		for i := range list.Items {
			if list.Items[i].Spec.Type == paasv1beta1.GitCredentialGitHubApp {
				creds = append(creds, Credential{ClusterID: id, Credential: list.Items[i]})
			}
		}
		mu.Lock()
		found[id] = creds
		mu.Unlock()
		return nil
	})
	var out []Credential
	for _, r := range results {
		if r.Err != nil {
			return nil, r.Err
		}
		out = append(out, found[r.ClusterID]...)
	}
	return out, nil
}
