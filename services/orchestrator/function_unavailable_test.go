package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func (h *fnHarness) reconcileUnavailable() {
	h.t.Helper()
	r := &FunctionUnavailableReconciler{Client: h.c}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: fnNamespace, Name: fnName})
	require.NoError(h.t, err)
}

func TestFunctionUnavailableReconciler_marksTheFunctionNotReadyWithKnativeUnavailable(t *testing.T) {
	// Arrange
	h := newFnHarness(t, fnObjects(fnVerA)...)

	// Act
	h.reconcileUnavailable()

	// Assert
	fn := h.function()
	ready := condition(fn, paasv1beta1.ConditionFunctionReady)
	require.NotNil(t, ready)
	require.Equal(t, "False", string(ready.Status))
	require.Equal(t, reasonKnativeUnavailable, ready.Reason)
	require.Equal(t, fn.Generation, ready.ObservedGeneration)
	require.Empty(t, fn.Status.Hostname)
}

func TestFunctionUnavailableReconciler_createsNoKnativeResources(t *testing.T) {
	// Arrange
	h := newFnHarness(t, fnObjects(fnVerA)...)

	// Act
	h.reconcileUnavailable()

	// Assert
	_, found := h.configuration()
	require.False(t, found)
}

func TestFunctionUnavailableReconciler_ignoresAMissingFunction(t *testing.T) {
	// Arrange
	h := newFnHarness(t)

	// Act / Assert
	h.reconcileUnavailable()
}
