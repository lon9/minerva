package orchestrator

import (
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Thin wrappers over unstructured.Nested*: the Flagger Canary is handled
// unstructured so the Orchestrator does not import Flagger's Go module just for
// one CRD (it only writes a small spec and reads status.phase/canaryWeight).

func unstructuredString(o *unstructured.Unstructured, fields ...string) (string, bool, error) {
	return unstructured.NestedString(o.Object, fields...)
}

func unstructuredBool(o *unstructured.Unstructured, fields ...string) (bool, bool, error) {
	return unstructured.NestedBool(o.Object, fields...)
}

func unstructuredInt(o *unstructured.Unstructured, fields ...string) (int64, bool, error) {
	return unstructured.NestedInt64(o.Object, fields...)
}

func unstructuredSlice(o *unstructured.Unstructured, fields ...string) ([]any, bool, error) {
	return unstructured.NestedSlice(o.Object, fields...)
}
