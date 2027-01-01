// Package quotareport lets a service that reserves Project quota
// (application, function, database) report how many resources it really has,
// so Project Service can correct reservations leaked by a failed return
// (IMP-21). The count is only trusted when every workload cluster was read.
package quotareport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"google.golang.org/grpc"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/usagesource"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const (
	// DefaultInterval is how often a pass runs. A drift is corrected on the
	// second pass that sees it, so a leak is repaired within about two intervals.
	DefaultInterval = 10 * time.Minute
	// DefaultClusterTimeout bounds counting one cluster.
	DefaultClusterTimeout = 30 * time.Second
	// reportTimeout bounds one whole pass, so a hung Project Service cannot block later ticks.
	reportTimeout = 2 * time.Minute
)

// Client is the part of ProjectPlatformAdminServiceClient the reporter needs.
type Client interface {
	ReconcileQuota(ctx context.Context, in *projectv1.ReconcileQuotaRequest, opts ...grpc.CallOption) (*projectv1.ReconcileQuotaResponse, error)
}

// CountFunc counts one cluster's resources per Project. ctx already names the
// cluster (kubeclient.WithCluster), or none for a single-cluster deployment.
type CountFunc func(ctx context.Context) (map[string]int, error)

// Reporter reports one quota kind.
type Reporter struct {
	// Kind is the quota kind (projectrepo.QuotaKind*).
	Kind string
	// ClusterIDs are the workload clusters to count; empty means the client's
	// context-free default, the single-cluster setup.
	ClusterIDs func() []string
	Count      CountFunc
	Client     Client
	// ClusterTimeout defaults to DefaultClusterTimeout.
	ClusterTimeout time.Duration
}

// Once counts every cluster and reports the sum. One unreadable cluster fails
// the pass without reporting: Projects missing from the report count as zero,
// so a partial count would shrink their reservations.
func (r *Reporter) Once(ctx context.Context) (*projectv1.ReconcileQuotaResponse, error) {
	total, err := r.countAll(ctx)
	if err != nil {
		return nil, err
	}
	req := &projectv1.ReconcileQuotaRequest{Kind: r.Kind}
	for projectID, n := range total {
		if n > 0 {
			req.Counts = append(req.Counts, &projectv1.ProjectQuotaCount{ProjectId: projectID, Count: int32(n)})
		}
	}
	resp, err := r.Client.ReconcileQuota(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("quotareport: report %s quota: %w", r.Kind, err)
	}
	return resp, nil
}

func (r *Reporter) countAll(ctx context.Context) (map[string]int, error) {
	var clusters []string
	if r.ClusterIDs != nil {
		clusters = r.ClusterIDs()
	}
	if len(clusters) == 0 {
		counts, err := r.Count(ctx)
		if err != nil {
			return nil, fmt.Errorf("quotareport: count %s: %w", r.Kind, err)
		}
		return counts, nil
	}
	timeout := r.ClusterTimeout
	if timeout <= 0 {
		timeout = DefaultClusterTimeout
	}
	var mu sync.Mutex
	total := map[string]int{}
	results := usagesource.ForEachCluster(ctx, clusters, timeout, 0, func(ctx context.Context, id string) error {
		counts, err := r.Count(kubeclient.WithCluster(ctx, id))
		if err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		for projectID, n := range counts {
			total[projectID] += n
		}
		return nil
	})
	var errs []error
	for _, res := range results {
		if res.Err != nil {
			errs = append(errs, fmt.Errorf("cluster %s: %w", res.ClusterID, res.Err))
		}
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("quotareport: count %s: %w", r.Kind, errors.Join(errs...))
	}
	return total, nil
}

// Run reports once immediately and then every interval until ctx ends. A
// failed pass is logged and the next tick tries again.
func (r *Reporter) Run(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	if interval <= 0 {
		interval = DefaultInterval
	}
	run := func() {
		runCtx, cancel := context.WithTimeout(ctx, min(interval, reportTimeout))
		defer cancel()
		if _, err := r.Once(runCtx); err != nil && ctx.Err() == nil {
			logger.ErrorContext(ctx, "quotareport: pass failed; reservations left as they were", "kind", r.Kind, "error", err)
		}
	}
	run()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

// CountByProject counts the objects of list's kind per project-id label,
// page by page. Objects without the label are not counted, as they were never
// reserved for a Project.
func CountByProject(ctx context.Context, c client.Reader, list client.ObjectList) (map[string]int, error) {
	counts := map[string]int{}
	err := kubeclient.EachPage(ctx, c, list, kubeclient.DefaultPageSize, func() error {
		items, err := meta.ExtractList(list)
		if err != nil {
			return err
		}
		for _, item := range items {
			obj, err := meta.Accessor(item)
			if err != nil {
				return err
			}
			if projectID := obj.GetLabels()[paasv1beta1.LabelProjectID]; projectID != "" {
				counts[projectID]++
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return counts, nil
}
