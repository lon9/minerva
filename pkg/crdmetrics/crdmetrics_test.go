package crdmetrics_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/crdmetrics"
)

func scheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := paasv1beta1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func collect(t *testing.T, reader *metric.ManualReader) map[string]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "paas_crd_objects" {
				continue
			}
			for _, dp := range m.Data.(metricdata.Gauge[int64]).DataPoints {
				kind, _ := dp.Attributes.Value("kind")
				got[kind.AsString()] = dp.Value
			}
		}
	}
	return got
}

func TestRegister_ReportsObjectCountPerKind(t *testing.T) {
	// Arrange
	c := fake.NewClientBuilder().WithScheme(scheme(t)).WithObjects(
		&paasv1beta1.Application{Name: "a1", Namespace: "env-1"},
		&paasv1beta1.Application{Name: "a2", Namespace: "env-2"},
		&paasv1beta1.Build{Name: "b1", Namespace: "env-1"},
	).Build()
	reader := metric.NewManualReader()
	meter := metric.NewMeterProvider(metric.WithReader(reader)).Meter("test")

	// Act
	err := crdmetrics.Register(meter, c, []crdmetrics.Kind{
		{Name: "Application", GVK: paasv1beta1.GroupVersion.WithKind("Application")},
		{Name: "Build", GVK: paasv1beta1.GroupVersion.WithKind("Build")},
		{Name: "Release", GVK: paasv1beta1.GroupVersion.WithKind("Release")},
	}, slog.Default())
	got := collect(t, reader)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"Application": 2, "Build": 1, "Release": 0}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("kind %s = %d, want %d (all: %v)", k, got[k], v, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("series = %v, want exactly %v", got, want)
	}
}

func TestRegister_OmitsKindWhoseListFails(t *testing.T) {
	// Arrange: a failed List must not be exported as 0 objects.
	c := fake.NewClientBuilder().WithScheme(scheme(t)).WithInterceptorFuncs(interceptor.Funcs{
		List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if pl, ok := list.(*metav1.PartialObjectMetadataList); ok && pl.Kind == "Build" {
				return errors.New("boom")
			}
			return cl.List(ctx, list, opts...)
		},
	}).WithObjects(&paasv1beta1.Application{Name: "a1", Namespace: "env-1"}).Build()
	reader := metric.NewManualReader()
	meter := metric.NewMeterProvider(metric.WithReader(reader)).Meter("test")

	// Act
	err := crdmetrics.Register(meter, c, []crdmetrics.Kind{
		{Name: "Application", GVK: paasv1beta1.GroupVersion.WithKind("Application")},
		{Name: "Build", GVK: paasv1beta1.GroupVersion.WithKind("Build")},
	}, slog.Default())
	got := collect(t, reader)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["Build"]; ok {
		t.Errorf("Build series exported despite List failure: %v", got)
	}
	if got["Application"] != 1 {
		t.Errorf("Application = %d, want 1", got["Application"])
	}
}

func TestRegister_RejectsEmptyKinds(t *testing.T) {
	meter := metric.NewMeterProvider().Meter("test")
	if err := crdmetrics.Register(meter, fake.NewClientBuilder().Build(), nil, slog.Default()); err == nil {
		t.Fatal("expected error for empty kinds")
	}
}
