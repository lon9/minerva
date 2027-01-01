package main

import (
	"context"
	"maps"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// Every kind application-admin reserves must also be reported: a kind left out keeps a leaked
// reservation for good, because Project Service only corrects what is reported (IMP-21).
func TestQuotaReportersCountEveryKindApplicationAdminReserves(t *testing.T) {
	// Arrange: one Application, and two Volumes, one of them being deleted but still holding its disk.
	scheme := runtime.NewScheme()
	if err := paasv1beta1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	meta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Name: name, Namespace: "env-e", Labels: map[string]string{paasv1beta1.LabelProjectID: "p"}}
	}
	deleting := meta("v2")
	deleting.Finalizers = []string{"test/hold"}
	now := metav1.Now()
	deleting.DeletionTimestamp = &now
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&paasv1beta1.Application{ObjectMeta: meta("a")},
		&paasv1beta1.Volume{ObjectMeta: meta("v1")},
		&paasv1beta1.Volume{ObjectMeta: deleting},
	).Build()

	// Act
	got := map[string]map[string]int{}
	for _, r := range quotaReporters(kube, nil, nil) {
		counts, err := r.Count(context.Background())
		if err != nil {
			t.Fatalf("count %s: %v", r.Kind, err)
		}
		got[r.Kind] = counts
	}

	// Assert
	want := map[string]map[string]int{"application": {"p": 1}, "volume": {"p": 2}}
	if !maps.EqualFunc(got, want, maps.Equal[map[string]int, map[string]int]) {
		t.Errorf("reported %v, want %v", got, want)
	}
}
