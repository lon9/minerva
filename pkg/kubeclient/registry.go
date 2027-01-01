package kubeclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// DefaultClusterID is the cluster db/project/migrations/000008 seeds, and the
// only one a Registry serves when no per-cluster kubeconfigs are configured
// (the single-cluster setup of ADR-0097, where Platform and workloads share a
// cluster).
const DefaultClusterID = "default"

// ErrUnknownCluster is returned for a cluster ID the Registry was not
// configured with.
var ErrUnknownCluster = errors.New("kubeclient: unknown workload cluster")

// ClustersDirEnvVar is the variable every admin service reads its workload
// clusters from: a directory holding one "<cluster ID>.kubeconfig" file per
// cluster (the mounted kube-clusters Secret). The directory is read again while
// the service runs, so a cluster is added, changed or removed without a
// restart. Unset means the single-cluster setup (DefaultClusterID from
// KUBECONFIG / in-cluster).
const ClustersDirEnvVar = "PLATFORM_KUBE_CLUSTERS_DIR"

// KubeconfigSuffix ends the name of a cluster's kubeconfig file in the
// directory of ClustersDirEnvVar; the rest of the name is the cluster ID.
const KubeconfigSuffix = ".kubeconfig"

// DefaultClustersRefreshInterval is how often a directory-backed Registry
// reads its directory again. A mounted Secret reaches the Pod after the
// kubelet's own sync, so a shorter interval buys nothing.
const DefaultClustersRefreshInterval = 30 * time.Second

// StartRegistryFromEnv builds the Registry for ClustersDirEnvVar, then starts
// the refresh loop and the reachability probe on the global OTel meter. It is
// the startup sequence every workload-cluster-facing cmd runs.
func StartRegistryFromEnv(ctx context.Context, getenv func(string) string, logger *slog.Logger) (*Registry, error) {
	r, err := NewRegistryFromEnv(getenv)
	if err != nil {
		return nil, err
	}
	r.Watch(ctx, DefaultClustersRefreshInterval, logger)
	if err := r.StartReachabilityProbe(ctx, otel.Meter(OTelMeterName), logger); err != nil {
		return nil, err
	}
	return r, nil
}

// NewRegistryFromEnv builds the Registry for ClustersDirEnvVar. A directory
// without any cluster is an error at startup, so a mis-mounted Secret does not
// quietly leave the service with no cluster.
func NewRegistryFromEnv(getenv func(string) string) (*Registry, error) {
	limits, err := LimitsFromEnv(getenv)
	if err != nil {
		return nil, err
	}
	dir := getenv(ClustersDirEnvVar)
	if dir == "" {
		return NewRegistryWithLimits(nil, limits), nil
	}
	r, err := newDirRegistry(dir, func(path string) (client.Client, error) {
		return newFromKubeconfig(path, limits)
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ClustersDirEnvVar, err)
	}
	r.loadConfig = func(path string) (*rest.Config, error) { return loadRESTConfig(path, limits) }
	return r, nil
}

// Registry hands out one controller-runtime client per workload cluster
// (ADR-0097: a Project's Environments and Applications live on one cluster).
// Clients are built on first use and reused; a failed build is not cached, so
// a cluster that was unreachable at first use recovers on its own.
type Registry struct {
	dir        string // empty: a fixed set of clusters
	build      func(kubeconfigPath string) (client.Client, error)
	loadConfig func(kubeconfigPath string) (*rest.Config, error)

	mu           sync.Mutex
	kubeconfigs  map[string]string // cluster ID to kubeconfig path
	fingerprints map[string]string // cluster ID to a digest of its kubeconfig (directory mode)
	clients      map[string]client.Client
	configs      map[string]*rest.Config
}

// NewRegistry serves the clusters in kubeconfigs (cluster ID to kubeconfig
// path). With none, it serves DefaultClusterID from KUBECONFIG or the
// in-cluster config, exactly as New does.
func NewRegistry(kubeconfigs map[string]string) *Registry {
	return NewRegistryWithLimits(kubeconfigs, DefaultLimits())
}

// NewRegistryWithLimits is NewRegistry with the rate and timeout every client
// and RESTConfig of the Registry carries.
func NewRegistryWithLimits(kubeconfigs map[string]string, limits Limits) *Registry {
	r := newRegistry(kubeconfigs, func(path string) (client.Client, error) {
		return newFromKubeconfig(path, limits)
	})
	r.loadConfig = func(path string) (*rest.Config, error) { return loadRESTConfig(path, limits) }
	return r
}

func newRegistry(kubeconfigs map[string]string, build func(string) (client.Client, error)) *Registry {
	if len(kubeconfigs) == 0 {
		kubeconfigs = map[string]string{DefaultClusterID: ""}
	}
	return &Registry{
		kubeconfigs: kubeconfigs,
		build:       build,
		loadConfig:  func(path string) (*rest.Config, error) { return loadRESTConfig(path, DefaultLimits()) },
		clients:     make(map[string]client.Client, len(kubeconfigs)),
		configs:     make(map[string]*rest.Config, len(kubeconfigs)),
	}
}

// Client returns the client for clusterID, or ErrUnknownCluster.
func (r *Registry) Client(clusterID string) (client.Client, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	path, ok := r.kubeconfigs[clusterID]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownCluster, clusterID)
	}
	if c, ok := r.clients[clusterID]; ok {
		return c, nil
	}
	c, err := r.build(path)
	if err != nil {
		return nil, fmt.Errorf("kubeclient: cluster %q: %w", clusterID, err)
	}
	r.clients[clusterID] = c
	return c, nil
}

// RESTConfig returns a copy of the rest configuration for clusterID, or
// ErrUnknownCluster. It is for callers that need more than the typed client,
// such as reaching a Service through the apiserver's proxy subresource
// (ADR-0099). The copy is the caller's to modify. A failed load is not cached.
func (r *Registry) RESTConfig(clusterID string) (*rest.Config, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	path, ok := r.kubeconfigs[clusterID]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownCluster, clusterID)
	}
	if cfg, ok := r.configs[clusterID]; ok {
		return rest.CopyConfig(cfg), nil
	}
	cfg, err := r.loadConfig(path)
	if err != nil {
		return nil, fmt.Errorf("kubeclient: cluster %q: %w", clusterID, err)
	}
	r.configs[clusterID] = cfg
	return rest.CopyConfig(cfg), nil
}

// ClusterIDs returns the configured cluster IDs, for callers that must visit
// every cluster (for example a cluster-wide report). Read it at each use, not
// once at startup: a directory-backed Registry changes the list while running.
func (r *Registry) ClusterIDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]string, 0, len(r.kubeconfigs))
	for id := range r.kubeconfigs {
		ids = append(ids, id)
	}
	return ids
}

// restConfigFromKubeconfig loads the kubeconfig at path. A Registry client is
// built once and never rebuilt, so a credential rotates only if the kubeconfig
// references it by file: client-go re-reads a `tokenFile` (for example a
// projected ServiceAccount token) as it changes, whereas an inline token or
// client certificate stays pinned until the process restarts.
func restConfigFromKubeconfig(path string) (*rest.Config, error) {
	cfg, err := clientcmd.BuildConfigFromFlags("", path)
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig %s: %w", path, err)
	}
	return cfg, nil
}

// loadRESTConfig loads the kubeconfig at path, or KUBECONFIG / the in-cluster
// config when path is empty.
func loadRESTConfig(path string, limits Limits) (*rest.Config, error) {
	var cfg *rest.Config
	var err error
	if path == "" {
		cfg, err = ctrl.GetConfig()
		if err != nil {
			return nil, fmt.Errorf("load kubernetes config (set KUBECONFIG or run in-cluster): %w", err)
		}
	} else if cfg, err = restConfigFromKubeconfig(path); err != nil {
		return nil, err
	}
	limits.apply(cfg)
	return cfg, nil
}

// newFromKubeconfig builds a client from the kubeconfig file at path, or from
// KUBECONFIG / the in-cluster config when path is empty.
func newFromKubeconfig(path string, limits Limits) (client.Client, error) {
	if path == "" {
		return newWithLimits(limits)
	}
	restConfig, err := loadRESTConfig(path, limits)
	if err != nil {
		return nil, err
	}
	scheme, err := NewScheme()
	if err != nil {
		return nil, err
	}
	ensureControllerRuntimeLogger()
	c, err := client.New(restConfig, client.Options{Scheme: scheme})
	if err != nil {
		return nil, fmt.Errorf("create kubernetes client: %w", err)
	}
	return c, nil
}

// newDirRegistry serves the clusters of the directory at dir and fails when it
// holds none.
func newDirRegistry(dir string, build func(string) (client.Client, error)) (*Registry, error) {
	r := newRegistry(map[string]string{DefaultClusterID: ""}, build)
	r.dir = dir
	r.kubeconfigs = map[string]string{}
	if err := r.Refresh(); err != nil {
		return nil, err
	}
	return r, nil
}

// Refresh reads the Registry's directory again. A cluster whose file is new is
// added, one whose file is gone is removed, and one whose file changed has its
// cached client and REST config dropped, so the next call builds them from the
// new kubeconfig. A Registry over a fixed set of clusters has nothing to read.
//
// When the directory cannot be read, or holds no cluster, the previous list is
// kept and an error is returned: it is never read as "back to the default
// cluster", which would send every call to the Platform's own apiserver.
func (r *Registry) Refresh() error {
	if r.dir == "" {
		return nil
	}
	found, err := readClusterDir(r.dir)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return fmt.Errorf("kubeclient: no %s file in %s", "*"+KubeconfigSuffix, r.dir)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	kubeconfigs := make(map[string]string, len(found))
	for id, c := range found {
		kubeconfigs[id] = c.path
		if old, ok := r.fingerprints[id]; ok && old != c.fingerprint {
			delete(r.clients, id)
			delete(r.configs, id)
		}
	}
	for id := range r.kubeconfigs {
		if _, ok := found[id]; !ok {
			delete(r.clients, id)
			delete(r.configs, id)
		}
	}
	fingerprints := make(map[string]string, len(found))
	for id, c := range found {
		fingerprints[id] = c.fingerprint
	}
	r.kubeconfigs = kubeconfigs
	r.fingerprints = fingerprints
	return nil
}

// Fingerprint identifies the current kubeconfig of clusterID. It changes when
// the file's content does, so a caller that keeps something built from the
// cluster's connection (an HTTP client) can tell when to build it again. It is
// empty for a cluster not read from a directory.
func (r *Registry) Fingerprint(clusterID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fingerprints[clusterID]
}

// Watch calls Refresh every interval until ctx ends, logging a failure when it
// starts and again when it stops. It does not block. It does nothing for a
// Registry over a fixed set of clusters.
func (r *Registry) Watch(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	if r.dir == "" {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		failing := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			err := r.Refresh()
			switch {
			case err != nil && !failing:
				logger.WarnContext(ctx, "kubeclient: cannot refresh the workload clusters, keeping the previous list", "dir", r.dir, "error", err)
			case err == nil && failing:
				logger.InfoContext(ctx, "kubeclient: refreshing the workload clusters works again", "dir", r.dir)
			}
			failing = err != nil
		}
	}()
}

type clusterFile struct{ path, fingerprint string }

// readClusterDir lists the "<ID>.kubeconfig" files of dir. A mounted Secret
// also holds dot entries (..data and the timestamped directory behind it),
// which are skipped; the path it returns goes through the directory, so it
// follows the Secret's symlink to the current content.
func readClusterDir(dir string) (map[string]clusterFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("kubeclient: read clusters directory: %w", err)
	}
	found := make(map[string]clusterFile, len(entries))
	for _, e := range entries {
		name := e.Name()
		id, ok := strings.CutSuffix(name, KubeconfigSuffix)
		if !ok || id == "" || strings.HasPrefix(name, ".") {
			continue
		}
		path := filepath.Join(dir, name)
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("kubeclient: read kubeconfig of cluster %q: %w", id, err)
		}
		sum := sha256.Sum256(body)
		found[id] = clusterFile{path: path, fingerprint: hex.EncodeToString(sum[:])}
	}
	return found, nil
}

// StaticClusters is a cluster list that never changes, for callers that take a
// func() []string (Registry.ClusterIDs) and for tests.
func StaticClusters(ids ...string) func() []string {
	return func() []string { return ids }
}
