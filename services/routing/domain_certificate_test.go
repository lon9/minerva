package routing

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func certWithReady(generation, observed int64, status string) *unstructured.Unstructured {
	c := &unstructured.Unstructured{Object: map[string]any{}}
	c.SetGeneration(generation)
	cond := map[string]any{"type": "Ready", "status": status}
	if observed != 0 {
		cond["observedGeneration"] = observed
	}
	_ = unstructured.SetNestedSlice(c.Object, []any{cond}, "status", "conditions")
	return c
}

func TestCertificateReady_ignoresAReadyConditionObservedForAnOlderSpec(t *testing.T) {
	tests := []struct {
		name       string
		generation int64
		observed   int64
		want       bool
	}{
		{"current generation", 3, 3, true},
		{"older generation", 3, 2, false},
		{"no observedGeneration reported", 3, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			ready, _, _ := certificateReady(certWithReady(tt.generation, tt.observed, "True"))

			// Assert
			require.Equal(t, tt.want, ready)
		})
	}
}

func TestContainsAll_toleratesDefaultedFieldsInsideListItems(t *testing.T) {
	want := map[string]any{"routes": []any{map[string]any{"match": "Host(`a`)", "services": []any{map[string]any{"name": "svc", "port": int64(80)}}}}}
	tests := []struct {
		name string
		have map[string]any
		ok   bool
	}{
		{"defaults added to items", map[string]any{"routes": []any{map[string]any{"match": "Host(`a`)", "priority": int64(0), "services": []any{map[string]any{"name": "svc", "port": int64(80), "weight": int64(1)}}}}}, true},
		{"item value differs", map[string]any{"routes": []any{map[string]any{"match": "Host(`b`)", "services": []any{map[string]any{"name": "svc", "port": int64(80)}}}}}, false},
		{"extra item", map[string]any{"routes": []any{map[string]any{"match": "Host(`a`)", "services": []any{map[string]any{"name": "svc", "port": int64(80)}}}, map[string]any{}}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.ok, containsAll(tt.have, want))
		})
	}
}
