package nodeagent_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/nodeagent"
)

// testMeterReader collects everything recorded through the global
// MeterProvider for the lifetime of this test binary, installed once in
// TestMain rather than per-test. See the equivalent comment in
// pkg/observability/authz_metrics_test.go: otel.SetMeterProvider only
// re-delegates already-vended instruments (such as
// observability.RecordAuthzCheckDuration's package-level histogram) the
// first time it is called in the process, so a per-test save/restore would
// only take effect for the first test to run.
var testMeterReader *sdkmetric.ManualReader

func TestMain(m *testing.M) {
	testMeterReader = sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(resource.NewSchemaless()),
		sdkmetric.WithReader(testMeterReader),
	)
	otel.SetMeterProvider(mp)
	os.Exit(m.Run())
}

// checkDurationCount returns minerva.authz.check.duration's current
// cumulative count for attrs, or 0 if that attribute set has not been
// recorded yet.
func checkDurationCount(t *testing.T, attrs attribute.Set) uint64 {
	t.Helper()
	var got metricdata.ResourceMetrics
	if err := testMeterReader.Collect(context.Background(), &got); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	for _, sm := range got.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "minerva.authz.check.duration" {
				continue
			}
			hist, ok := m.Data.(metricdata.Histogram[float64])
			if !ok {
				continue
			}
			for _, dp := range hist.DataPoints {
				if dp.Attributes.Equals(&attrs) {
					return dp.Count
				}
			}
		}
	}
	return 0
}

func TestServer_CheckPermission_cacheHit_recordsL1TierDuration(t *testing.T) {
	// Arrange
	l1Attrs := attribute.NewSet(attribute.String("tier", "l1"), attribute.Bool("allowed", true))
	before := checkDurationCount(t, l1Attrs)
	backend := &fakeBackend{
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: true}, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	req := &iamv1.CheckPermissionRequest{ProjectId: "project-1", Principal: principal(), PermissionKey: "application.deploy"}

	// Act: first call misses L1 and forwards; second call hits L1.
	if _, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("unexpected error on first call: %v", err)
	}
	if _, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("unexpected error on second call: %v", err)
	}

	// Assert: exactly one l1 sample (the hit) - the miss/forward is not
	// double-counted here, since services/iam/authz records its own l2/l3
	// sample for that request instead.
	if after := checkDurationCount(t, l1Attrs); after != before+1 {
		t.Fatalf("expected tier=l1/allowed=true count to increase by 1, got %d -> %d", before, after)
	}
}

func TestServer_CheckPermission_cacheMiss_doesNotRecordL1Tier(t *testing.T) {
	// Arrange
	l1Attrs := attribute.NewSet(attribute.String("tier", "l1"), attribute.Bool("allowed", false))
	before := checkDurationCount(t, l1Attrs)
	backend := &fakeBackend{
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: false}, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	req := &iamv1.CheckPermissionRequest{ProjectId: "project-1", Principal: principal(), PermissionKey: "application.deploy"}

	// Act: a single call, guaranteed to miss L1 (fresh cache).
	if _, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Assert: no l1 sample recorded for the forwarded (miss) call.
	if after := checkDurationCount(t, l1Attrs); after != before {
		t.Fatalf("expected tier=l1/allowed=false count to stay at %d (miss should not record l1), got %d", before, after)
	}
}

func TestServer_CheckPermissions_partialHit_recordsL1OnlyForTheHitKey(t *testing.T) {
	// Arrange: warm L1 for "a" only, mirroring
	// TestServer_CheckPermissions_partialHit_onlyForwardsMissingKeys.
	l1Attrs := attribute.NewSet(attribute.String("tier", "l1"), attribute.Bool("allowed", true))
	before := checkDurationCount(t, l1Attrs)
	backend := &fakeBackend{
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: true}, nil
		},
		checkPermissionsFn: func(in *iamv1.CheckPermissionsRequest) (*iamv1.CheckPermissionsResponse, error) {
			allowed := make(map[string]bool, len(in.PermissionKeys))
			for _, k := range in.PermissionKeys {
				allowed[k] = true
			}
			return &iamv1.CheckPermissionsResponse{Allowed: allowed}, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	ctx := context.Background()
	if _, err := s.CheckPermission(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionRequest{ProjectId: "project-1", Principal: principal(), PermissionKey: "a"})); err != nil {
		t.Fatalf("unexpected error warming cache: %v", err)
	}

	// Act
	if _, err := s.CheckPermissions(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionsRequest{
		ProjectId: "project-1", Principal: principal(), PermissionKeys: []string{"a", "b", "c"},
	})); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Assert: exactly one l1 sample from the CheckPermissions call ("a"
	// hit) - "b"/"c" were forwarded and are not nodeagent's to record.
	if after := checkDurationCount(t, l1Attrs); after != before+1 {
		t.Fatalf("expected tier=l1/allowed=true count to increase by 1, got %d -> %d", before, after)
	}
}
