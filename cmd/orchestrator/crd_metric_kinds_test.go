package main

import "testing"

func TestCRDMetricKindsAddsFunctionKindsOnlyWithKnative(t *testing.T) {
	// Arrange
	names := func(knative bool) map[string]bool {
		out := map[string]bool{}
		for _, k := range crdMetricKinds(knative) {
			out[k.Name] = true
		}
		return out
	}

	// Act
	off, on := names(false), names(true)

	// Assert
	for _, n := range []string{"Function", "FunctionVersion", "KnativeRevision"} {
		if off[n] {
			t.Errorf("%s counted with Knative disabled; its CRD may be absent", n)
		}
		if !on[n] {
			t.Errorf("%s not counted with Knative enabled", n)
		}
	}
	if !off["Application"] || !on["Application"] {
		t.Error("Application must always be counted")
	}
}
