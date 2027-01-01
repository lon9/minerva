package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
)

const (
	fnName      = "fn-aaaaaaaaaa"
	fnVerA      = "fnv-aaaaaaaaaa"
	fnVerB      = "fnv-bbbbbbbbbb"
	fnNamespace = "env-e1"
	fnImage     = "registry.example/fn@sha256:abc"
	fnBuildID   = "build-1"
)

type fnHarness struct {
	t      *testing.T
	c      client.Client
	cfg    Config
	events *captureEvents
}

func newFnHarness(t *testing.T, objs ...client.Object) *fnHarness {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	scheme.AddKnownTypeWithName(FunctionConfigurationGVK, &unstructured.Unstructured{})
	list := FunctionConfigurationGVK
	list.Kind += "List"
	scheme.AddKnownTypeWithName(list, &unstructured.UnstructuredList{})
	scheme.AddKnownTypeWithName(FunctionRevisionGVK, &unstructured.Unstructured{})
	revList := FunctionRevisionGVK
	revList.Kind += "List"
	scheme.AddKnownTypeWithName(revList, &unstructured.UnstructuredList{})
	for _, gvk := range []schema.GroupVersionKind{TraefikIngressRouteGVK, TraefikMiddlewareGVK} {
		scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		gvk.Kind += "List"
		scheme.AddKnownTypeWithName(gvk, &unstructured.UnstructuredList{})
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Function{}, &paasv1beta1.FunctionVersion{}).Build()
	return &fnHarness{t: t, c: c, events: &captureEvents{}, cfg: Config{KnativeEnabled: true, WorkloadIdentityAudience: testAudience, AppsBaseDomain: testAppsDomain}}
}

func (h *fnHarness) reconcile() {
	h.t.Helper()
	h.reconcileResult()
}

func (h *fnHarness) reconcileResult() reconcile.Result {
	h.t.Helper()
	r := &FunctionReconciler{Client: h.c, Config: h.cfg, Notifications: h.events}
	res, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: fnNamespace, Name: fnName})
	require.NoError(h.t, err)
	return res
}

func (h *fnHarness) function() *paasv1beta1.Function {
	h.t.Helper()
	var fn paasv1beta1.Function
	require.NoError(h.t, h.c.Get(context.Background(), types.NamespacedName{Namespace: fnNamespace, Name: fnName}, &fn))
	return &fn
}

func (h *fnHarness) version(name string) *paasv1beta1.FunctionVersion {
	h.t.Helper()
	var v paasv1beta1.FunctionVersion
	require.NoError(h.t, h.c.Get(context.Background(), types.NamespacedName{Namespace: fnNamespace, Name: name}, &v))
	return &v
}

func (h *fnHarness) configuration() (*unstructured.Unstructured, bool) {
	h.t.Helper()
	c := &unstructured.Unstructured{}
	c.SetGroupVersionKind(FunctionConfigurationGVK)
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: fnNamespace, Name: fnName}, c)
	if client.IgnoreNotFound(err) != nil {
		h.t.Fatal(err)
	}
	return c, err == nil
}

// knativeReports plays Knative: it writes the Configuration status the
// Configuration controller would after observing the current generation.
func (h *fnHarness) knativeReports(readyRevision, readyStatus, reason, message string) {
	h.t.Helper()
	c, ok := h.configuration()
	require.True(h.t, ok, "Configuration must exist")
	status := map[string]any{
		"observedGeneration": c.GetGeneration(),
		"conditions": []any{map[string]any{
			"type": "Ready", "status": readyStatus, "reason": reason, "message": message,
		}},
	}
	if readyRevision != "" {
		status["latestReadyRevisionName"] = readyRevision
	}
	require.NoError(h.t, unstructured.SetNestedField(c.Object, status, "status"))
	require.NoError(h.t, h.c.Update(context.Background(), c))
}

func fnObjects(active string, extra ...client.Object) []client.Object {
	fn := testFunction()
	fn.Spec.ActiveVersionRef = active
	verA, verB := testFunctionVersion(), testFunctionVersion()
	verA.Name, verB.Name = fnVerA, fnVerB
	verA.Spec.BuildRef, verB.Spec.BuildRef = fnBuildID, fnBuildID
	build := &paasv1beta1.Build{
		Name: fnBuildID, Namespace: fnNamespace,
		Status: paasv1beta1.BuildStatus{ImageRef: fnImage},
	}
	return append([]client.Object{fn, verA, verB, build}, extra...)
}

func condition(fn *paasv1beta1.Function, t string) *metav1.Condition {
	return apimeta.FindStatusCondition(fn.Status.Conditions, t)
}

func TestFunctionReconciler_withoutAnActiveVersionItIsNotReadyButHasAServiceAccount(t *testing.T) {
	h := newFnHarness(t, fnObjects("")...)

	h.reconcile()

	fn := h.function()
	ready := condition(fn, paasv1beta1.ConditionFunctionReady)
	require.NotNil(t, ready)
	require.Equal(t, metav1.ConditionFalse, ready.Status)
	require.Equal(t, reasonNoActiveVersion, ready.Reason)
	require.Equal(t, fnName, fn.Status.ServiceAccountName)
	var sa corev1.ServiceAccount
	require.NoError(t, h.c.Get(context.Background(), types.NamespacedName{Namespace: fnNamespace, Name: fnName}, &sa))
	require.False(t, *sa.AutomountServiceAccountToken)
	_, exists := h.configuration()
	require.False(t, exists)
}

func TestFunctionReconciler_createsTheConfigurationAndWaitsForKnative(t *testing.T) {
	h := newFnHarness(t, fnObjects(fnVerA)...)

	h.reconcile()

	cfg, exists := h.configuration()
	require.True(t, exists)
	require.Equal(t, fnName+"-"+fnVerA, mustNested(t, cfg, unstructured.NestedString, "spec", "template", "metadata", "name"))
	fn := h.function()
	require.Equal(t, metav1.ConditionFalse, condition(fn, paasv1beta1.ConditionFunctionReady).Status)
	require.Equal(t, reasonVersionNotReady, condition(fn, paasv1beta1.ConditionFunctionReady).Reason)
	require.Empty(t, fn.Status.CurrentVersionRef)
	require.Equal(t, paasv1beta1.FunctionVersionPending, h.version(fnVerA).Status.Phase)
}

func TestFunctionReconciler_becomesReadyOnceKnativeServesTheRevision(t *testing.T) {
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.reconcile()
	h.knativeReports(fnName+"-"+fnVerA, "True", "", "")

	h.reconcile()

	fn := h.function()
	require.Equal(t, metav1.ConditionTrue, condition(fn, paasv1beta1.ConditionFunctionReady).Status)
	require.Nil(t, condition(fn, paasv1beta1.ConditionFunctionDegraded))
	require.Equal(t, fnVerA, fn.Status.CurrentVersionRef)
	require.Equal(t, paasv1beta1.FunctionVersionReady, h.version(fnVerA).Status.Phase)
}

func TestFunctionReconciler_keepsTheOldVersionCurrentWhileTheNewOneIsPreparing(t *testing.T) {
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.reconcile()
	h.knativeReports(fnName+"-"+fnVerA, "True", "", "")
	h.reconcile()
	fn := h.function()
	fn.Spec.ActiveVersionRef = fnVerB
	require.NoError(t, h.c.Update(context.Background(), fn))

	h.reconcile()

	cfg, _ := h.configuration()
	require.Equal(t, fnName+"-"+fnVerB, mustNested(t, cfg, unstructured.NestedString, "spec", "template", "metadata", "name"))
	fn = h.function()
	require.Equal(t, fnVerA, fn.Status.CurrentVersionRef, "traffic stays on the old Revision")
	require.Equal(t, metav1.ConditionFalse, condition(fn, paasv1beta1.ConditionFunctionReady).Status)
	require.Equal(t, paasv1beta1.FunctionVersionReady, h.version(fnVerA).Status.Phase)
	require.Equal(t, paasv1beta1.FunctionVersionPending, h.version(fnVerB).Status.Phase)
}

func TestFunctionReconciler_supersedesTheOldVersionAfterTheSwitch(t *testing.T) {
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.reconcile()
	h.knativeReports(fnName+"-"+fnVerA, "True", "", "")
	h.reconcile()
	fn := h.function()
	fn.Spec.ActiveVersionRef = fnVerB
	require.NoError(t, h.c.Update(context.Background(), fn))
	h.reconcile()
	h.knativeReports(fnName+"-"+fnVerB, "True", "", "")

	h.reconcile()

	require.Equal(t, fnVerB, h.function().Status.CurrentVersionRef)
	require.Equal(t, paasv1beta1.FunctionVersionSuperseded, h.version(fnVerA).Status.Phase)
	require.Equal(t, paasv1beta1.FunctionVersionReady, h.version(fnVerB).Status.Phase)
}

func TestFunctionReconciler_aFailingRevisionDegradesTheFunctionAndFailsTheVersion(t *testing.T) {
	cases := []struct {
		name, message, wantReason string
	}{
		{"generic failure", "Revision \"x\" failed with message: Back-off pulling image", reasonVersionNotReady},
		{"root image", "container has runAsNonRoot and image will run as root", reasonNonRootRequired},
		{"resource quota", "Revision failed: pods \"x-deployment\" is forbidden: exceeded quota: env-quota, requested: limits.memory=256Mi", reasonQuotaExceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newFnHarness(t, fnObjects(fnVerA)...)
			h.reconcile()
			h.knativeReports("", "False", "RevisionFailed", tc.message)

			h.reconcile()

			fn := h.function()
			degraded := condition(fn, paasv1beta1.ConditionFunctionDegraded)
			require.NotNil(t, degraded)
			require.Equal(t, metav1.ConditionTrue, degraded.Status)
			require.Equal(t, tc.wantReason, degraded.Reason)
			require.Contains(t, degraded.Message, tc.message)
			require.Equal(t, metav1.ConditionFalse, condition(fn, paasv1beta1.ConditionFunctionReady).Status)
			require.Equal(t, paasv1beta1.FunctionVersionFailed, h.version(fnVerA).Status.Phase)
		})
	}
}

func TestFunctionReconciler_ignoresAConfigurationStatusKnativeHasNotCaughtUpWith(t *testing.T) {
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.reconcile()
	cfg, _ := h.configuration()
	cfg.SetGeneration(2)
	require.NoError(t, h.c.Update(context.Background(), cfg))
	h.knativeReports(fnName+"-"+fnVerA, "True", "", "")
	cfg, _ = h.configuration()
	require.NoError(t, unstructured.SetNestedField(cfg.Object, int64(1), "status", "observedGeneration"))
	require.NoError(t, h.c.Update(context.Background(), cfg))

	h.reconcile()

	require.Empty(t, h.function().Status.CurrentVersionRef, "a stale Ready must not be trusted")
}

func TestFunctionReconciler_aBuildWithoutAnImageIsBuildMissing(t *testing.T) {
	objs := fnObjects(fnVerA)
	for _, o := range objs {
		if b, ok := o.(*paasv1beta1.Build); ok {
			b.Status.ImageRef = ""
		}
	}
	h := newFnHarness(t, objs...)

	h.reconcile()

	ready := condition(h.function(), paasv1beta1.ConditionFunctionReady)
	require.Equal(t, reasonBuildMissing, ready.Reason)
	_, exists := h.configuration()
	require.False(t, exists)
}

func TestFunctionReconciler_aMissingVersionIsReportedNotFatal(t *testing.T) {
	h := newFnHarness(t, fnObjects("fnv-zzzzzzzzzz")...)

	h.reconcile()

	require.Equal(t, reasonVersionNotFound, condition(h.function(), paasv1beta1.ConditionFunctionReady).Reason)
}

func TestFunctionReconciler_aMissingConfigRevisionIsReported(t *testing.T) {
	objs := fnObjects(fnVerA)
	for _, o := range objs {
		if v, ok := o.(*paasv1beta1.FunctionVersion); ok {
			v.Spec.ConfigRef = "cfg-missing"
		}
	}
	h := newFnHarness(t, objs...)

	h.reconcile()

	require.Equal(t, reasonConfigNotFound, condition(h.function(), paasv1beta1.ConditionFunctionReady).Reason)
	_, exists := h.configuration()
	require.False(t, exists)
}

func TestFunctionReconciler_doesNotRewriteAnUnchangedConfiguration(t *testing.T) {
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.reconcile()
	before, _ := h.configuration()

	h.reconcile()

	after, _ := h.configuration()
	require.Equal(t, before.GetResourceVersion(), after.GetResourceVersion())
}

func revisionObject(name, function string, age int) *unstructured.Unstructured {
	rev := &unstructured.Unstructured{Object: map[string]any{}}
	rev.SetGroupVersionKind(FunctionRevisionGVK)
	rev.SetName(name)
	rev.SetNamespace(fnNamespace)
	rev.SetLabels(map[string]string{knativeConfigurationLabel: function})
	// A larger age is older.
	rev.SetCreationTimestamp(metav1.NewTime(fixedNow.Add(-time.Duration(age) * time.Hour)))
	return rev
}

func (h *fnHarness) revisionNames() []string {
	h.t.Helper()
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(FunctionRevisionGVK.GroupVersion().WithKind("RevisionList"))
	require.NoError(h.t, h.c.List(context.Background(), &list, client.InNamespace(fnNamespace)))
	names := make([]string, 0, len(list.Items))
	for _, it := range list.Items {
		names = append(names, it.GetName())
	}
	return names
}

func TestFunctionReconciler_prunesRevisionsBeyondTheNewestTwo(t *testing.T) {
	// Arrange: four old Revisions, then the active one Ready
	active := fnName + "-" + fnVerA
	h := newFnHarness(t, append(fnObjects(fnVerA),
		revisionObject(fnName+"-old1", fnName, 4),
		revisionObject(fnName+"-old2", fnName, 3),
		revisionObject(fnName+"-old3", fnName, 2),
		revisionObject(active, fnName, 0),
		revisionObject("other-fn-rev", "fn-other", 9),
	)...)
	h.reconcile()
	h.knativeReports(active, "True", "", "")

	// Act
	h.reconcile()

	// Assert: the active Revision and the newest other one stay; other Functions are untouched
	require.ElementsMatch(t, []string{active, fnName + "-old3", "other-fn-rev"}, h.revisionNames())
}

func TestFunctionReconciler_neverPrunesTheRevisionStillServingTraffic(t *testing.T) {
	// Arrange: A serves, B is active but not ready; A is the oldest Revision
	revA, revB := fnName+"-"+fnVerA, fnName+"-"+fnVerB
	h := newFnHarness(t, append(fnObjects(fnVerA),
		revisionObject(revA, fnName, 9),
		revisionObject(fnName+"-newer1", fnName, 2),
		revisionObject(fnName+"-newer2", fnName, 1),
	)...)
	h.reconcile()
	h.knativeReports(revA, "True", "", "")
	h.reconcile()
	fn := h.function()
	fn.Spec.ActiveVersionRef = fnVerB
	require.NoError(t, h.c.Update(context.Background(), fn))
	h.reconcile()
	// Knative creates B's Revision only after the Configuration names it
	require.NoError(t, h.c.Create(context.Background(), revisionObject(revB, fnName, 0)))
	h.knativeReports(revA, "Unknown", "", "")

	// Act
	h.reconcile()

	// Assert
	require.Contains(t, h.revisionNames(), revA)
	require.Contains(t, h.revisionNames(), revB)
}

func TestFunctionReconciler_doesNotPruneWhileTheVersionIsNotReady(t *testing.T) {
	h := newFnHarness(t, append(fnObjects(fnVerA),
		revisionObject(fnName+"-old1", fnName, 3),
		revisionObject(fnName+"-old2", fnName, 2),
		revisionObject(fnName+"-old3", fnName, 1),
	)...)

	h.reconcile()

	require.Len(t, h.revisionNames(), 3)
}

func TestFunctionReconciler_notifiesOnceWhenAVersionBecomesReady(t *testing.T) {
	// Arrange
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.reconcile()
	require.Empty(t, h.events.events)
	h.knativeReports(fnName+"-"+fnVerA, "True", "", "")

	// Act
	h.reconcile()
	h.reconcile()

	// Assert
	require.Len(t, h.events.events, 1)
	ev := h.events.events[0]
	require.Equal(t, "function.deployed", ev.EventType)
	require.Equal(t, platformevents.ScopeProject, ev.Scope)
	require.Equal(t, platformevents.SeverityInfo, ev.Severity)
	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.Payload), &payload))
	require.Equal(t, fnName, payload["function_id"])
	require.Equal(t, fnVerA, payload["function_version_id"])
	require.Equal(t, "e1", payload["environment_id"], "the Console links to the Function through its Environment")
}

func TestFunctionReconciler_notifiesOnceWhenAVersionFails(t *testing.T) {
	// Arrange
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.reconcile()
	h.knativeReports("", "False", "RevisionFailed", "Back-off pulling image")

	// Act
	h.reconcile()
	h.reconcile()

	// Assert
	require.Len(t, h.events.events, 1)
	ev := h.events.events[0]
	require.Equal(t, "function.failed", ev.EventType)
	require.Equal(t, platformevents.SeverityError, ev.Severity)
	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.Payload), &payload))
	require.Equal(t, fnVerA, payload["function_version_id"])
	require.Contains(t, payload["message"], "Back-off pulling image")
}

func oldFunctionVersion(name, function string, age int) *paasv1beta1.FunctionVersion {
	ver := testFunctionVersion()
	ver.Name = name
	ver.Spec.FunctionRef = function
	ver.Spec.BuildRef = fnBuildID
	// A larger age is older.
	ver.CreationTimestamp = metav1.NewTime(fixedNow.Add(-time.Duration(age+1) * time.Hour))
	return ver
}

func (h *fnHarness) versionNames() []string {
	h.t.Helper()
	var list paasv1beta1.FunctionVersionList
	require.NoError(h.t, h.c.List(context.Background(), &list, client.InNamespace(fnNamespace)))
	names := make([]string, 0, len(list.Items))
	for _, it := range list.Items {
		names = append(names, it.Name)
	}
	return names
}

func TestFunctionReconciler_prunesFunctionVersionsBeyondTheNewestTen(t *testing.T) {
	// Arrange: twelve old Versions (the oldest two are past retention), one of another Function, the active one Ready
	var old []client.Object
	for i := range 12 {
		old = append(old, oldFunctionVersion(fmt.Sprintf("fnv-old%02d", i), fnName, 100-i))
	}
	other := oldFunctionVersion("fnv-other", "fn-other", 500)
	active := fnName + "-" + fnVerA
	h := newFnHarness(t, append(fnObjects(fnVerA), append(old, other)...)...)
	h.reconcile()
	h.knativeReports(active, "True", "", "")

	// Act
	h.reconcile()

	// Assert: old00 and old01 are the oldest; the newest ten (counting the active one at age 0) stay
	names := h.versionNames()
	require.NotContains(t, names, "fnv-old00")
	require.NotContains(t, names, "fnv-old01")
	require.Contains(t, names, "fnv-old02")
	require.Contains(t, names, fnVerA)
	require.Contains(t, names, "fnv-other")
}

func TestFunctionReconciler_neverPrunesTheServingFunctionVersion(t *testing.T) {
	// Arrange: A serves and is the oldest Version; B is active but not ready; twelve newer ones exist
	var objs []client.Object
	for i := range 12 {
		objs = append(objs, oldFunctionVersion(fmt.Sprintf("fnv-new%02d", i), fnName, 50-i))
	}
	objs = append(objs, oldFunctionVersion(fnVerA, fnName, 999), oldFunctionVersion(fnVerB, fnName, -1))
	h := newFnHarness(t, append(fnObjectsWithoutVersions(fnVerA), objs...)...)
	revA := fnName + "-" + fnVerA
	h.reconcile()
	h.knativeReports(revA, "True", "", "")
	h.reconcile()
	fn := h.function()
	fn.Spec.ActiveVersionRef = fnVerB
	require.NoError(t, h.c.Update(context.Background(), fn))
	h.reconcile()
	h.knativeReports(revA, "Unknown", "", "")

	// Act
	h.reconcile()

	// Assert
	require.Contains(t, h.versionNames(), fnVerA)
	require.Contains(t, h.versionNames(), fnVerB)
}

func TestFunctionReconciler_doesNotPruneFunctionVersionsWhileNotReady(t *testing.T) {
	var objs []client.Object
	for i := range 12 {
		objs = append(objs, oldFunctionVersion(fmt.Sprintf("fnv-old%02d", i), fnName, 100-i))
	}
	h := newFnHarness(t, append(fnObjects(fnVerA), objs...)...)

	h.reconcile()

	require.Len(t, h.versionNames(), 14)
}

// fnObjectsWithoutVersions is fnObjects minus the two default FunctionVersions,
// for tests that need to give them their own creation times.
func fnObjectsWithoutVersions(active string) []client.Object {
	var kept []client.Object
	for _, o := range fnObjects(active) {
		if _, isVersion := o.(*paasv1beta1.FunctionVersion); !isVersion {
			kept = append(kept, o)
		}
	}
	return kept
}

func (h *fnHarness) activate(version string) {
	h.t.Helper()
	fn := h.function()
	fn.Spec.ActiveVersionRef = version
	require.NoError(h.t, h.c.Update(context.Background(), fn))
}

func TestFunctionReconciler_rollbackDeletesTheStaleRevisionKnativeWouldRefuseToRecreate(t *testing.T) {
	// Arrange: B serves and the Revision of the older Version A is still retained.
	// Knative rejects a template that names an existing Revision ("already
	// exists"), so the retained one must be removed before the Configuration
	// points back at it.
	revA, revB := fnName+"-"+fnVerA, fnName+"-"+fnVerB
	h := newFnHarness(t, append(fnObjects(fnVerB), revisionObject(revA, fnName, 2), revisionObject(revB, fnName, 0))...)
	h.reconcile()
	h.knativeReports(revB, "True", "", "")
	h.reconcile()
	require.ElementsMatch(t, []string{revA, revB}, h.revisionNames())

	// Act
	h.activate(fnVerA)
	h.reconcile()

	// Assert: only the rollback target's Revision is gone; the serving one stays
	require.ElementsMatch(t, []string{revB}, h.revisionNames())
	cfg, _ := h.configuration()
	name, _, _ := unstructured.NestedString(cfg.Object, "spec", "template", "metadata", "name")
	require.Equal(t, revA, name)
}

func TestFunctionReconciler_keepsTheRevisionTheConfigurationAlreadyPointsAt(t *testing.T) {
	// Arrange: A is active and its Revision exists
	revA := fnName + "-" + fnVerA
	h := newFnHarness(t, append(fnObjects(fnVerA), revisionObject(revA, fnName, 0))...)
	h.reconcile()

	// Act: a second reconcile with an unchanged template
	h.reconcile()

	// Assert
	require.ElementsMatch(t, []string{revA}, h.revisionNames())
}

func TestFunctionReconciler_aChangedTemplateUnderTheSameRevisionNameRecreatesTheRevision(t *testing.T) {
	// Arrange: A's Revision exists, then the platform config (here the gateway
	// URL) changes. Knative refuses a template change without a name change, so
	// the Configuration and its Revision must be replaced.
	revA := fnName + "-" + fnVerA
	h := newFnHarness(t, append(fnObjects(fnVerA), revisionObject(revA, fnName, 0))...)
	h.cfg.GatewayURL = "http://localhost:8000"
	h.reconcile()
	before, _ := h.configuration()

	// Act
	h.cfg.GatewayURL = "http://traefik.traefik.svc:8000"
	h.reconcile() // deletes the stale Configuration and Revision
	h.reconcile() // recreates the Configuration

	// Assert
	require.Empty(t, h.revisionNames())
	after, exists := h.configuration()
	require.True(t, exists)
	require.NotEqual(t, before.GetAnnotations()[annotationDesiredHash], after.GetAnnotations()[annotationDesiredHash])
}

// The Version's phase is persisted first, so a later write failing must not
// lose the notification (REL-009).
func TestFunctionReconciler_readyIsNotifiedOnceWhenALaterStatusWriteFails(t *testing.T) {
	// Arrange
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.reconcile()
	h.knativeReports(fnName+"-"+fnVerA, "True", "", "")
	failing := interceptor.NewClient(h.c.(client.WithWatch), interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			if _, ok := obj.(*paasv1beta1.Function); ok {
				return errors.New("apiserver unavailable")
			}
			return c.SubResource(sub).Update(ctx, obj, opts...)
		},
	})
	r := &FunctionReconciler{Client: failing, Config: h.cfg, Notifications: h.events}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: fnNamespace, Name: fnName})
	require.Error(t, err)

	// Act
	h.reconcile()

	// Assert
	require.Len(t, h.events.events, 1)
	require.Equal(t, "function.deployed", h.events.events[0].EventType)
}
