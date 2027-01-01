package usagesource

import (
	"context"
	"sort"
	"sync"
	"time"
)

// DefaultClusterConcurrency bounds how many workload clusters are read at once.
const DefaultClusterConcurrency = 8

// ClusterResult is the outcome of fn for one cluster.
type ClusterResult struct {
	ClusterID string
	Err       error
}

// ForEachCluster runs fn for every cluster in parallel, at most limit at a time
// (DefaultClusterConcurrency when limit <= 0), each under its own timeout so one
// slow cluster cannot hold up the others. Results come back sorted by cluster
// ID. fn must not share unsynchronised state between clusters.
func ForEachCluster(ctx context.Context, clusterIDs []string, timeout time.Duration, limit int, fn func(ctx context.Context, clusterID string) error) []ClusterResult {
	if limit <= 0 {
		limit = DefaultClusterConcurrency
	}
	ids := append([]string(nil), clusterIDs...)
	sort.Strings(ids)
	results := make([]ClusterResult, len(ids))
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			cctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			results[i] = ClusterResult{ClusterID: id, Err: fn(cctx, id)}
		})
	}
	wg.Wait()
	return results
}
