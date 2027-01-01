package config

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/usagesource"
)

const (
	// DefaultKeepPerConfig is ADR-0078's starting point: each config keeps its
	// newest ten revisions.
	DefaultKeepPerConfig = 10
	// DefaultOrphanGrace is how old a Secret without a ConfigRevision must be
	// before it is collected. CreateConfigRevision writes the Secret before the
	// CRD, so a young Secret may belong to a Create that is still in flight.
	DefaultOrphanGrace = time.Hour
)

// GCOptions tunes a GarbageCollector; zero values select the defaults.
type GCOptions struct {
	// KeepPerConfig is how many of a config's newest revisions are never collected.
	KeepPerConfig int
	// OrphanGrace is the minimum age of an unreferenced Secret before it is deleted.
	OrphanGrace time.Duration
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Clusters are the workload clusters to sweep in turn (ADR-0097). The
	// collector's client must then be a kubeclient.Routed. Empty means the
	// client's context-free default, the single-cluster setup.
	Clusters func() []string
	// ClusterTimeout bounds one cluster's sweep so a hung cluster cannot hold up
	// the others; zero means DefaultClusterTimeout.
	ClusterTimeout time.Duration
}

// DefaultClusterTimeout is the per-cluster sweep limit.
const DefaultClusterTimeout = 5 * time.Minute

// GCResult reports what one Collect removed.
type GCResult struct {
	// DeletedRevisions are the "namespace/name" of removed ConfigRevisions.
	DeletedRevisions []string
	// DeletedOrphanSecrets are Secrets that no ConfigRevision referenced.
	DeletedOrphanSecrets []SecretRef
}

// GarbageCollector removes ConfigRevisions nothing needs any more and the
// Secrets left behind by a crashed CreateConfigRevision (ADR-0078). It lives in
// config-admin because the Secret store is written only there (ADR-0082).
type GarbageCollector struct {
	client  client.Client
	secrets SecretStore
	opts    GCOptions
}

// NewGarbageCollector wires a GarbageCollector over a Kubernetes client and the SecretStore.
func NewGarbageCollector(c client.Client, secrets SecretStore, opts GCOptions) *GarbageCollector {
	if opts.KeepPerConfig <= 0 {
		opts.KeepPerConfig = DefaultKeepPerConfig
	}
	if opts.OrphanGrace <= 0 {
		opts.OrphanGrace = DefaultOrphanGrace
	}
	if opts.ClusterTimeout <= 0 {
		opts.ClusterTimeout = DefaultClusterTimeout
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &GarbageCollector{client: c, secrets: secrets, opts: opts}
}

// Collect runs one sweep across every Environment namespace. A revision is
// deleted only when it is outside its config's newest KeepPerConfig revisions
// and no Release of its namespace pins it: a Rollback target must keep its
// config (ADR-0078 Consequences). Failures do not stop the sweep; they are
// joined into the returned error alongside whatever was removed.
func (g *GarbageCollector) Collect(ctx context.Context) (GCResult, error) {
	var clusters []string
	if g.opts.Clusters != nil {
		clusters = g.opts.Clusters()
	}
	if len(clusters) == 0 {
		return g.collectCluster(ctx)
	}
	perCluster := make(map[string]GCResult, len(clusters))
	var mu sync.Mutex
	results := usagesource.ForEachCluster(ctx, clusters, g.opts.ClusterTimeout, 0, func(ctx context.Context, id string) error {
		result, err := g.collectCluster(kubeclient.WithCluster(ctx, id))
		mu.Lock()
		perCluster[id] = result
		mu.Unlock()
		return err
	})
	var (
		total GCResult
		errs  []error
	)
	for _, r := range results {
		res := perCluster[r.ClusterID]
		total.DeletedRevisions = append(total.DeletedRevisions, res.DeletedRevisions...)
		total.DeletedOrphanSecrets = append(total.DeletedOrphanSecrets, res.DeletedOrphanSecrets...)
		if r.Err != nil {
			errs = append(errs, fmt.Errorf("cluster %s: %w", r.ClusterID, r.Err))
		}
	}
	return total, errors.Join(errs...)
}

// collectCluster sweeps the one cluster ctx is routed to.
func (g *GarbageCollector) collectCluster(ctx context.Context) (GCResult, error) {
	revisions, err := listRevisionRefs(ctx, g.client)
	if err != nil {
		return GCResult{}, fmt.Errorf("config: gc: list config revisions: %w", err)
	}
	pinned, err := listPinnedRevisions(ctx, g.client)
	if err != nil {
		return GCResult{}, fmt.Errorf("config: gc: list releases: %w", err)
	}

	var (
		result GCResult
		errs   []error
	)
	removed := map[SecretRef]bool{}
	for _, rev := range g.collectable(revisions, pinned) {
		if err := removeRevision(ctx, g.client, g.secrets, rev.object()); err != nil {
			errs = append(errs, err)
			continue
		}
		result.DeletedRevisions = append(result.DeletedRevisions, rev.namespace+"/"+rev.name)
		removed[SecretRef{Namespace: rev.namespace, Name: rev.secretRef}] = true
	}

	// Listing the Secrets after the revisions is deliberate: a Secret written
	// between the two lists has no CRD in the first, and only the grace period
	// keeps it from looking orphaned.
	orphans, err := g.orphanSecrets(ctx, revisions, removed)
	if err != nil {
		errs = append(errs, err)
	}
	for _, ref := range orphans {
		if err := g.secrets.Delete(ctx, ref); err != nil {
			errs = append(errs, err)
			continue
		}
		result.DeletedOrphanSecrets = append(result.DeletedOrphanSecrets, ref)
	}
	return result, errors.Join(errs...)
}

// Run sweeps every interval until ctx is done. A failed sweep is logged and the
// next tick retries it.
func (g *GarbageCollector) Run(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		result, err := g.Collect(ctx)
		if err != nil {
			logger.ErrorContext(ctx, "config-admin: gc sweep", "error", err)
		}
		if len(result.DeletedRevisions) > 0 || len(result.DeletedOrphanSecrets) > 0 {
			logger.InfoContext(ctx, "config-admin: gc sweep removed config",
				"revisions", len(result.DeletedRevisions), "orphan_secrets", len(result.DeletedOrphanSecrets))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// collectable picks the revisions outside each config's newest KeepPerConfig
// that no Release pins.
func (g *GarbageCollector) collectable(all []revisionRef, pinned map[revisionKey]bool) []revisionRef {
	byConfig := map[configKey][]revisionRef{}
	for _, rev := range all {
		key := configKey{namespace: rev.namespace, config: rev.configName}
		byConfig[key] = append(byConfig[key], rev)
	}
	var out []revisionRef
	for _, revs := range byConfig {
		slices.SortFunc(revs, func(a, b revisionRef) int { return int(b.revision - a.revision) })
		if len(revs) <= g.opts.KeepPerConfig {
			continue
		}
		for _, rev := range revs[g.opts.KeepPerConfig:] {
			if !pinned[revisionKey{namespace: rev.namespace, name: rev.name}] {
				out = append(out, rev)
			}
		}
	}
	return out
}

// orphanSecrets lists managed Secrets that no remaining ConfigRevision
// references and that are older than the grace period.
func (g *GarbageCollector) orphanSecrets(ctx context.Context, revisions []revisionRef, removed map[SecretRef]bool) ([]SecretRef, error) {
	referenced := map[SecretRef]bool{}
	for _, rev := range revisions {
		if rev.secretRef != "" {
			referenced[SecretRef{Namespace: rev.namespace, Name: rev.secretRef}] = true
		}
	}
	// Listing is per Environment Namespace: config-admin holds no cluster-wide Secret read
	// (IMP-14), and the Secrets it wrote all live in an Environment's Namespace.
	var envs paasv1beta1.EnvironmentList
	if err := kubeclient.ListPaged(ctx, g.client, &envs); err != nil {
		return nil, fmt.Errorf("config: gc: list environments: %w", err)
	}
	var stored []StoredSecret
	for i := range envs.Items {
		inNamespace, err := g.secrets.List(ctx, paasv1beta1.NamespaceName(envs.Items[i].Spec.EnvironmentID))
		if err != nil {
			return nil, err
		}
		stored = append(stored, inNamespace...)
	}
	cutoff := g.opts.Now().Add(-g.opts.OrphanGrace)
	var orphans []SecretRef
	for _, secret := range stored {
		if referenced[secret.Ref] || removed[secret.Ref] || secret.CreatedAt.After(cutoff) {
			continue
		}
		orphans = append(orphans, secret.Ref)
	}
	return orphans, nil
}

type (
	configKey   struct{ namespace, config string }
	revisionKey struct{ namespace, name string }
)

// revisionRef is the slice of a ConfigRevision the sweep needs. Holding these
// instead of whole objects keeps the sweep's memory to a few strings per
// revision, since the page that was listed is dropped after each visit.
type revisionRef struct {
	namespace, name, configName, secretRef string
	revision                               int64
}

// object rebuilds just enough of the ConfigRevision to delete it.
func (r revisionRef) object() *paasv1beta1.ConfigRevision {
	rev := &paasv1beta1.ConfigRevision{}
	rev.Namespace, rev.Name = r.namespace, r.name
	rev.Spec.SecretName = r.secretRef
	return rev
}

func listRevisionRefs(ctx context.Context, c client.Reader) ([]revisionRef, error) {
	var (
		list paasv1beta1.ConfigRevisionList
		out  []revisionRef
	)
	err := kubeclient.EachPage(ctx, c, &list, kubeclient.DefaultPageSize, func() error {
		for i := range list.Items {
			rev := &list.Items[i]
			out = append(out, revisionRef{
				namespace: rev.Namespace, name: rev.Name, configName: rev.Spec.ConfigName,
				secretRef: rev.Spec.SecretName, revision: int64(rev.Spec.Revision),
			})
		}
		return nil
	})
	return out, err
}

// listPinnedRevisions returns the revisions some Release's ConfigRef names.
func listPinnedRevisions(ctx context.Context, c client.Reader) (map[revisionKey]bool, error) {
	var list paasv1beta1.ReleaseList
	pinned := map[revisionKey]bool{}
	err := kubeclient.EachPage(ctx, c, &list, kubeclient.DefaultPageSize, func() error {
		for i := range list.Items {
			if ref := list.Items[i].Spec.ConfigRef; ref != "" {
				pinned[revisionKey{namespace: list.Items[i].Namespace, name: ref}] = true
			}
		}
		return nil
	})
	return pinned, err
}
