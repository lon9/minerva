package storage

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"

	"google.golang.org/grpc"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	// orphanBatchSize is the most ids Project Service accepts per call (ADR-0082).
	orphanBatchSize     = 500
	orphanReportTimeout = 2 * time.Minute
	orphanLogLimit      = 20
)

// MissingProjectFinder asks Project Service which of the ids no longer exist.
type MissingProjectFinder interface {
	FindMissingProjects(ctx context.Context, projectIDs []string) ([]string, error)
}

type platformMissingClient interface {
	FindMissingResources(ctx context.Context, in *projectv1.FindMissingResourcesRequest, opts ...grpc.CallOption) (*projectv1.FindMissingResourcesResponse, error)
}

// ProjectMissingFinder is MissingProjectFinder over ProjectPlatformAdminService.
type ProjectMissingFinder struct{ client platformMissingClient }

func NewProjectMissingFinder(c platformMissingClient) ProjectMissingFinder {
	return ProjectMissingFinder{client: c}
}

func (f ProjectMissingFinder) FindMissingProjects(ctx context.Context, projectIDs []string) ([]string, error) {
	resp, err := f.client.FindMissingResources(ctx, &projectv1.FindMissingResourcesRequest{ProjectIds: projectIDs})
	if err != nil {
		return nil, err
	}
	return resp.GetMissingProjectIds(), nil
}

// OrphanReporter finds Bucket CRDs whose Project no longer exists. Buckets live
// on the Platform cluster, which application's orphan report does not visit. It
// only reports: deleting on a false positive would destroy a tenant's objects.
type OrphanReporter struct {
	client client.Client
	finder MissingProjectFinder
}

func NewOrphanReporter(c client.Client, finder MissingProjectFinder) *OrphanReporter {
	return &OrphanReporter{client: c, finder: finder}
}

// Find returns "namespace/name" of every orphaned Bucket, sorted. Any failure
// is an error, never an empty list that would read as "no orphans".
func (r *OrphanReporter) Find(ctx context.Context) ([]string, error) {
	byProject := map[string][]string{}
	var list paasv1beta1.BucketList
	if err := kubeclient.EachPage(ctx, r.client, &list, kubeclient.DefaultPageSize, func() error {
		for _, b := range list.Items {
			if id := b.Spec.ProjectID; id != "" {
				byProject[id] = append(byProject[id], b.Namespace+"/"+b.Name)
			}
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("storage: orphan report: list buckets: %w", err)
	}
	ids := make([]string, 0, len(byProject))
	for id := range byProject {
		ids = append(ids, id)
	}
	var orphans []string
	for chunk := range slices.Chunk(ids, orphanBatchSize) {
		missing, err := r.finder.FindMissingProjects(ctx, chunk)
		if err != nil {
			return nil, fmt.Errorf("storage: orphan report: find missing projects: %w", err)
		}
		for _, id := range missing {
			orphans = append(orphans, byProject[id]...)
		}
	}
	slices.Sort(orphans)
	return orphans, nil
}

// RunOrphanReport reports at once and then every interval until ctx ends. It
// exports paas_orphan_resources{kind="Bucket"}, the series application's report
// uses for the other kinds; a failed run leaves the last value.
func RunOrphanReport(ctx context.Context, r *OrphanReporter, meter metric.Meter, interval time.Duration, logger *slog.Logger) error {
	var count atomic.Int64
	var reported atomic.Bool
	_, err := meter.Int64ObservableGauge("paas_orphan_resources",
		metric.WithDescription("CRDs whose Project or Environment is missing from Project Service, by kind"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if reported.Load() {
				o.Observe(count.Load(), metric.WithAttributes(attribute.String("kind", "Bucket")))
			}
			return nil
		}))
	if err != nil {
		return fmt.Errorf("storage: register orphan gauge: %w", err)
	}
	run := func() {
		runCtx, cancel := context.WithTimeout(ctx, min(interval, orphanReportTimeout))
		defer cancel()
		orphans, err := r.Find(runCtx)
		if err != nil {
			if ctx.Err() == nil {
				logger.ErrorContext(ctx, "storage: orphan report failed; metric left at previous value", "error", err)
			}
			return
		}
		count.Store(int64(len(orphans)))
		reported.Store(true)
		if len(orphans) > 0 {
			logger.WarnContext(ctx, "storage: orphaned Buckets found (not deleted automatically)",
				"count", len(orphans), "buckets", orphans[:min(len(orphans), orphanLogLimit)])
		}
	}
	go func() {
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
	}()
	return nil
}
