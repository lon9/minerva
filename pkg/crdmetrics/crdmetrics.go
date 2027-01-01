// Package crdmetrics exports paas_crd_objects{kind}, the number of stored CRD
// objects per kind. It sizes etcd and the controller-runtime cache against
// real object counts (ADR-0082).
package crdmetrics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// MetricName is the exported gauge name.
const MetricName = "paas_crd_objects"

// Kind is one CRD kind to count. Name is the value of the "kind" attribute.
type Kind struct {
	Name string
	GVK  schema.GroupVersionKind
}

// Register adds the gauge to meter. Counts come from reader on each
// collection, listing metadata only so no spec/status is decoded. Pass a
// cache-backed client so a scrape does not hit the API server.
//
// A kind whose List fails is skipped for that collection rather than reported
// as 0 (and is logged), so an outage is not mistaken for an empty cluster.
func Register(meter metric.Meter, reader client.Reader, kinds []Kind, logger *slog.Logger) error {
	if len(kinds) == 0 {
		return errors.New("crdmetrics: no kinds to count")
	}
	_, err := meter.Int64ObservableGauge(MetricName,
		metric.WithDescription("Stored CRD objects, by kind"),
		metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
			for _, k := range kinds {
				n, err := count(ctx, reader, k.GVK)
				if err != nil {
					logger.WarnContext(ctx, "crdmetrics: count failed; series omitted", "kind", k.Name, "error", err)
					continue
				}
				o.Observe(n, metric.WithAttributes(attribute.String("kind", k.Name)))
			}
			return nil
		}))
	if err != nil {
		return fmt.Errorf("crdmetrics: register gauge: %w", err)
	}
	return nil
}

func count(ctx context.Context, reader client.Reader, gvk schema.GroupVersionKind) (int64, error) {
	list := &metav1.PartialObjectMetadataList{}
	list.SetGroupVersionKind(gvk)
	if err := reader.List(ctx, list); err != nil {
		return 0, err
	}
	return int64(len(list.Items)), nil
}
