package orchestrator

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func hostnameClaimant(t *testing.T, name, namespace string, created time.Time) *paasv1beta1.Function {
	t.Helper()
	fn := testFunction()
	fn.Name, fn.Namespace = name, namespace
	fn.UID = types.UID("uid-" + name)
	fn.Labels[paasv1beta1.LabelHostname] = fnHostLabel
	fn.CreationTimestamp = metav1.NewTime(created)
	return fn
}

func fnObjectsReplacing(active string, claimant *paasv1beta1.Function, extra ...client.Object) []client.Object {
	objs := fnObjects(active, extra...)
	objs[0] = claimant
	return objs
}

func TestFunctionReconciler_theYoungerOfTwoFunctionsClaimingAHostnameIsMarkedHostnameConflict(t *testing.T) {
	// Arrange
	now := time.Now()
	younger := hostnameClaimant(t, fnName, fnNamespace, now)
	younger.Spec.ActiveVersionRef = fnVerA
	older := hostnameClaimant(t, "fn-older", "env-other", now.Add(-time.Hour))
	h := newFnHarness(t, fnObjectsReplacing(fnVerA, younger, older)...)

	// Act
	h.reconcile()

	// Assert
	fn := h.function()
	ready := condition(fn, paasv1beta1.ConditionFunctionReady)
	require.Equal(t, metav1.ConditionFalse, ready.Status)
	require.Equal(t, reasonHostnameConflict, ready.Reason)
	require.Empty(t, fn.Status.Hostname)
	_, exists := h.configuration()
	require.False(t, exists, "the loser must not roll out")
}

func TestFunctionReconciler_theYoungerFunctionYieldsToAnOlderApplicationClaimingTheHostname(t *testing.T) {
	now := time.Now()
	fn := hostnameClaimant(t, fnName, fnNamespace, now)
	app := &paasv1beta1.Application{
		Name: "app-older", Namespace: "env-other",
		Labels:            map[string]string{paasv1beta1.LabelHostname: fnHostLabel},
		CreationTimestamp: metav1.NewTime(now.Add(-time.Hour))}
	h := newFnHarness(t, fnObjectsReplacing(fnVerA, fn, app)...)
	updated := h.function()
	updated.Spec.ActiveVersionRef = fnVerA
	require.NoError(t, h.c.Update(context.Background(), updated))

	h.reconcile()

	require.Equal(t, reasonHostnameConflict, condition(h.function(), paasv1beta1.ConditionFunctionReady).Reason)
}

func TestFunctionReconciler_theOlderOfTwoFunctionsClaimingAHostnameKeepsIt(t *testing.T) {
	now := time.Now()
	older := hostnameClaimant(t, fnName, fnNamespace, now.Add(-time.Hour))
	older.Spec.ActiveVersionRef = fnVerA
	younger := hostnameClaimant(t, "fn-younger", "env-other", now)
	h := newFnHarness(t, fnObjectsReplacing(fnVerA, older, younger)...)

	h.reconcile()

	fn := h.function()
	require.Equal(t, reasonVersionNotReady, condition(fn, paasv1beta1.ConditionFunctionReady).Reason)
	require.Equal(t, fnHostLabel+"."+testAppsDomain, fn.Status.Hostname)
	_, exists := h.configuration()
	require.True(t, exists)
}

func TestFunctionReconciler_aDeletedHostnameClaimantWakesTheFunctionsStillClaimingThatHostname(t *testing.T) {
	// Arrange
	now := time.Now()
	loser := hostnameClaimant(t, fnName, fnNamespace, now)
	unrelated := hostnameClaimant(t, "fn-unrelated", "env-other", now)
	unrelated.Labels[paasv1beta1.LabelHostname] = "another-host"
	h := newFnHarness(t, fnObjectsReplacing(fnVerA, loser, unrelated)...)
	r := &FunctionReconciler{Client: h.c, Config: h.cfg}
	deleted := hostnameClaimant(t, "fn-deleted", "env-gone", now.Add(-time.Hour))

	// Act
	fromFunction := r.hostnameClaimantToFunctionRequests(context.Background(), deleted)
	fromApplication := r.hostnameClaimantToFunctionRequests(context.Background(), &paasv1beta1.Application{
		Name: "app-deleted", Namespace: "env-gone",
		Labels: map[string]string{paasv1beta1.LabelHostname: fnHostLabel}})

	// Assert
	want := []reconcile.Request{{Namespace: fnNamespace, Name: fnName}}
	require.Equal(t, want, fromFunction)
	require.Equal(t, want, fromApplication)
}

func TestFunctionReconciler_anObjectWithoutAHostnameLabelWakesNothing(t *testing.T) {
	h := newFnHarness(t, fnObjects(fnVerA)...)
	r := &FunctionReconciler{Client: h.c, Config: h.cfg}

	got := r.hostnameClaimantToFunctionRequests(context.Background(), &paasv1beta1.Application{Name: "app", Namespace: "env-x"})

	require.Empty(t, got)
}

func TestFunctionReconciler_findsHostnameClaimantsThroughTheFieldIndexesWhenRegistered(t *testing.T) {
	// Arrange: the fake client rejects a MatchingFields list for a field that has no index,
	// so this only passes when both lookups go through the hostname indexes.
	scheme := runtime.NewScheme()
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	now := time.Now()
	younger := hostnameClaimant(t, fnName, fnNamespace, now)
	olderFn := hostnameClaimant(t, "fn-older", "env-other", now.Add(-time.Hour))
	otherFn := hostnameClaimant(t, "fn-other", "env-other", now.Add(-2*time.Hour))
	otherFn.Labels[paasv1beta1.LabelHostname] = "another-host"
	app := &paasv1beta1.Application{
		Name: "app-older", Namespace: "env-other",
		Labels:            map[string]string{paasv1beta1.LabelHostname: fnHostLabel},
		CreationTimestamp: metav1.NewTime(now.Add(-time.Hour))}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(younger, olderFn, otherFn, app).
		WithIndex(&paasv1beta1.Function{}, FunctionHostnameIndex, functionHostnameIndexer).
		WithIndex(&paasv1beta1.Application{}, ApplicationHostnameIndex, applicationHostnameIndexer).Build()
	r := &FunctionReconciler{Client: c, HostnameIndexed: true}

	// Act
	loses, err := r.losesHostname(context.Background(), younger)
	wakes := r.hostnameClaimantToFunctionRequests(context.Background(), app)

	// Assert
	require.NoError(t, err)
	require.True(t, loses)
	require.ElementsMatch(t, []reconcile.Request{
		{Namespace: younger.Namespace, Name: younger.Name}, {Namespace: olderFn.Namespace, Name: olderFn.Name},
	}, wakes)
}
