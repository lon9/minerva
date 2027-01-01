package database

import (
	"context"
	"fmt"
	"time"

	"github.com/lon9/minerva/pkg/kubeclient"
)

// UsageSample is what a Database's Postgres reported at SampleTime.
type UsageSample struct {
	StorageUsedBytes int64
	Connections      int32
	SampleTime       time.Time
}

// UsageSource reads a running Database's usage from the workload cluster's metrics backend
// (the CNPG exporter, scraped by Prometheus). A nil sample with a nil error means the backend
// has no data for the Database yet: it has just started or has not been scraped.
type UsageSource interface {
	DatabaseUsage(ctx context.Context, clusterID, namespace, databaseID string) (*UsageSample, error)
}

// Usage is a Database's footprint. Sample is nil while there is nothing to measure: the
// Database is stopped, or its metrics have not been scraped yet.
type Usage struct {
	StorageProvisionedGB int32
	Sample               *UsageSample
	LastSuccessfulBackup *time.Time
}

// WithUsageSource enables GetUsage. Without it GetUsage fails with ErrUsageUnavailable.
func WithUsageSource(src UsageSource) Option {
	return func(s *Service) { s.usage = src }
}

// GetUsage reports the Database's storage and connection use. Only the sample comes from the
// metrics backend; the provisioned size and last backup are read from the Database itself, so
// they are available even while the backend is not.
func (s *Service) GetUsage(ctx context.Context, projectID, environmentID, databaseID string) (Usage, error) {
	db, err := s.GetDatabase(ctx, projectID, environmentID, databaseID)
	if err != nil {
		return Usage{}, err
	}
	if s.usage == nil {
		return Usage{}, ErrUsageUnavailable
	}
	usage := Usage{StorageProvisionedGB: db.Spec.StorageGB, LastSuccessfulBackup: metaTime(db.Status.LastSuccessfulBackup)}
	if db.Spec.Suspended {
		return usage, nil
	}
	clusterID, err := kubeclient.ClusterFromContext(ctx)
	if err != nil {
		return Usage{}, fmt.Errorf("database: resolve workload cluster: %w", err)
	}
	if usage.Sample, err = s.usage.DatabaseUsage(ctx, clusterID, db.Namespace, db.Name); err != nil {
		return Usage{}, err
	}
	return usage, nil
}
