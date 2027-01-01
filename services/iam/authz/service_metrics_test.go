package authz_test

import (
	"context"
	"os"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz"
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

func TestService_CheckPermission_cacheHit_recordsL2TierDuration(t *testing.T) {
	// Arrange
	ctx := context.Background()
	attrs := attribute.NewSet(attribute.String("tier", "l2"), attribute.Bool("allowed", true))
	before := checkDurationCount(t, attrs)

	cache := newFakeCache()
	cache.store[fakeCacheKey(projectA, alice)] = rbac.NewPermissionSet().WithBit(1)
	svc := authz.NewService(
		&fakeRoleBindings{err: errMustNotBeCalled},
		&fakeGroups{err: errMustNotBeCalled},
		&fakeRoles{err: errMustNotBeCalled},
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: "application.deploy", BitIndex: 1}}},
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	allowed, err := svc.CheckPermission(ctx, projectA, alice, "application.deploy")
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if !allowed {
		t.Fatal("expected permission to be granted from the L2 cache")
	}

	// Assert
	if after := checkDurationCount(t, attrs); after != before+1 {
		t.Fatalf("expected tier=l2/allowed=true count to increase by 1, got %d -> %d", before, after)
	}
}

func TestService_CheckPermission_cacheMiss_recordsL3TierDuration(t *testing.T) {
	// Arrange
	ctx := context.Background()
	attrs := attribute.NewSet(attribute.String("tier", "l3"), attribute.Bool("allowed", true))
	before := checkDurationCount(t, attrs)

	cache := newFakeCache()
	svc := authz.NewService(
		&fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-viewer"}},
		}},
		&fakeGroups{},
		&fakeRoles{byID: map[string]repo.Role{
			"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
		}},
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}}},
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	allowed, err := svc.CheckPermission(ctx, projectA, alice, "application.view")
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if !allowed {
		t.Fatal("expected permission to be granted via the L3 fallback")
	}

	// Assert
	if after := checkDurationCount(t, attrs); after != before+1 {
		t.Fatalf("expected tier=l3/allowed=true count to increase by 1, got %d -> %d", before, after)
	}
}

func TestService_CheckPermissions_recordsOneSampleForEachResult(t *testing.T) {
	// Arrange
	ctx := context.Background()
	grantedAttrs := attribute.NewSet(attribute.String("tier", "l3"), attribute.Bool("allowed", true))
	deniedAttrs := attribute.NewSet(attribute.String("tier", "l3"), attribute.Bool("allowed", false))
	beforeGranted := checkDurationCount(t, grantedAttrs)
	beforeDenied := checkDurationCount(t, deniedAttrs)

	svc := authz.NewService(
		&fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-viewer"}},
		}},
		&fakeGroups{},
		&fakeRoles{byID: map[string]repo.Role{
			"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
		}},
		&fakePermissions{entries: []rbac.CatalogEntry{
			{PermissionKey: "application.view", BitIndex: 0},
			{PermissionKey: "application.delete", BitIndex: 1},
		}},
	)

	// Act
	results, err := svc.CheckPermissions(ctx, projectA, alice, []string{"application.view", "application.delete"})
	if err != nil {
		t.Fatalf("CheckPermissions: %v", err)
	}
	if !results["application.view"] || results["application.delete"] {
		t.Fatalf("unexpected results: %+v", results)
	}

	// Assert: one granted sample, one denied sample, both tier=l3 (no cache
	// configured on this Service).
	if after := checkDurationCount(t, grantedAttrs); after != beforeGranted+1 {
		t.Fatalf("expected granted (tier=l3/allowed=true) count to increase by 1, got %d -> %d", beforeGranted, after)
	}
	if after := checkDurationCount(t, deniedAttrs); after != beforeDenied+1 {
		t.Fatalf("expected denied (tier=l3/allowed=false) count to increase by 1, got %d -> %d", beforeDenied, after)
	}
}
