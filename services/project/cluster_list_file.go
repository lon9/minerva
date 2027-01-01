package project

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"
)

// ClusterListFile is project-admin's cluster list read from a file (a mounted
// ConfigMap) that is read again while the service runs. A change registers the
// clusters through SyncClusters; an unchanged file syncs nothing, so a state
// an operator set since (ACTIVE, DRAINING) is not touched again. A file that
// cannot be read or parsed is refused and the list in use stays, the check a
// failing rollout used to make at startup.
type ClusterListFile struct {
	path          string
	repo          clusterRegistrar
	defaultUnused bool

	mu   sync.Mutex
	hash [sha256.Size]byte
	ids  []string
}

// NewClusterListFile reads and syncs the list once and fails when it cannot,
// before the service listens. An empty path means no clusters are configured.
func NewClusterListFile(ctx context.Context, path string, repo clusterRegistrar, defaultUnused bool) (*ClusterListFile, error) {
	f := &ClusterListFile{path: path, repo: repo, defaultUnused: defaultUnused}
	if path == "" {
		if err := SyncClusters(ctx, repo, nil, defaultUnused); err != nil {
			return nil, err
		}
		return f, nil
	}
	if err := f.Refresh(ctx); err != nil {
		return nil, err
	}
	return f, nil
}

// IDs are the IDs of the clusters in the list now.
func (f *ClusterListFile) IDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.ids...)
}

// Refresh reads the file again and, when its content changed, syncs it. A sync
// that failed is tried again by the next Refresh.
func (f *ClusterListFile) Refresh(ctx context.Context) error {
	if f.path == "" {
		return nil
	}
	body, err := os.ReadFile(f.path)
	if err != nil {
		return fmt.Errorf("project: read cluster list: %w", err)
	}
	sum := sha256.Sum256(body)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ids != nil && sum == f.hash {
		return nil
	}
	clusters, err := ParseClusters(string(body))
	if err != nil {
		return err
	}
	if err := SyncClusters(ctx, f.repo, clusters, f.defaultUnused); err != nil {
		return err
	}
	ids := make([]string, 0, len(clusters))
	for _, c := range clusters {
		ids = append(ids, c.ID)
	}
	f.hash, f.ids = sum, ids
	return nil
}

// Watch calls Refresh every interval until ctx ends, logging a failure when it
// starts and again when it stops. It does not block.
func (f *ClusterListFile) Watch(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	if f.path == "" {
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
			err := f.Refresh(ctx)
			switch {
			case err != nil && !failing:
				logger.WarnContext(ctx, "project: cannot refresh the cluster list, keeping the one in use", "file", f.path, "error", err)
			case err == nil && failing:
				logger.InfoContext(ctx, "project: refreshing the cluster list works again", "file", f.path)
			}
			failing = err != nil
		}
	}()
}
