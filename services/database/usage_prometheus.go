package database

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"

	"github.com/lon9/minerva/services/workloadobs"
)

// InstantQuerier is the part of *workloadobs.Prometheus the usage source needs.
type InstantQuerier interface {
	QueryInstant(ctx context.Context, clusterID, promQL string) (workloadobs.MetricPoint, bool, error)
}

var _ InstantQuerier = (*workloadobs.Prometheus)(nil)

// PrometheusUsage is a UsageSource over the CNPG exporter's series. The Prometheus scrape job
// (deploy/helm/prometheus, cloudnativePG) copies the Pod's namespace, its cnpg.io/cluster label
// as database_id and its cnpg.io/instanceRole label as role; the queries read the primary only,
// so a replica's copy of the same data is not counted twice.
type PrometheusUsage struct{ prom InstantQuerier }

var _ UsageSource = (*PrometheusUsage)(nil)

// NewPrometheusUsage reads usage through prom.
func NewPrometheusUsage(prom InstantQuerier) *PrometheusUsage { return &PrometheusUsage{prom: prom} }

// identifier is what a Namespace name and a Database id must look like to be put into PromQL: a
// DNS label, which contains no character that is special there, so nothing needs escaping and a
// request can never widen the matcher beyond its own Database.
var identifier = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// DatabaseUsage reports the primary's total database size (WAL is not included) and its client
// connections. SampleTime is the older of the two samples.
func (p *PrometheusUsage) DatabaseUsage(ctx context.Context, clusterID, namespace, databaseID string) (*UsageSample, error) {
	if !identifier.MatchString(namespace) || !identifier.MatchString(databaseID) {
		return nil, fmt.Errorf("%w: namespace and database id must be DNS labels", ErrInvalidArgument)
	}
	selector := fmt.Sprintf(`namespace=%q, database_id=%q, role="primary"`, namespace, databaseID)
	size, sizeOK, err := p.query(ctx, clusterID, fmt.Sprintf(`sum(cnpg_pg_database_size_bytes{%s})`, selector))
	if err != nil {
		return nil, err
	}
	conns, connsOK, err := p.query(ctx, clusterID, fmt.Sprintf(`sum(cnpg_backends_total{%s})`, selector))
	if err != nil {
		return nil, err
	}
	if !sizeOK && !connsOK {
		return nil, nil
	}
	sample := &UsageSample{
		StorageUsedBytes: int64(math.Round(size.Value)),
		Connections:      int32(math.Round(conns.Value)),
		SampleTime:       size.Time,
	}
	if !sizeOK || (connsOK && conns.Time.Before(size.Time)) {
		sample.SampleTime = conns.Time
	}
	return sample, nil
}

func (p *PrometheusUsage) query(ctx context.Context, clusterID, promQL string) (workloadobs.MetricPoint, bool, error) {
	point, ok, err := p.prom.QueryInstant(ctx, clusterID, promQL)
	if errors.Is(err, workloadobs.ErrBackendUnavailable) {
		// The cause names the backend's address; the caller only needs to retry.
		return workloadobs.MetricPoint{}, false, ErrUsageUnavailable
	}
	return point, ok, err
}
