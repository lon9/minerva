package orchestrator

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	reconcile "sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/orchestrator/orchestratortest"
)

// startEnvtest boots a real kube-apiserver/etcd (no Docker). It skips when
// KUBEBUILDER_ASSETS is unset; run via `make test-orchestrator`.
// The isolation policies the Orchestrator requires are installed (IMP-13); startBareEnvtest leaves them out.
func startEnvtest(t *testing.T, standIns ...*apiextensionsv1.CustomResourceDefinition) client.Client {
	t.Helper()
	c := startBareEnvtest(t, standIns...)
	orchestratortest.InstallIsolationPolicies(t, c, IsolationPolicies)
	return c
}

func startBareEnvtest(t *testing.T, standIns ...*apiextensionsv1.CustomResourceDefinition) client.Client {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; run `make test-orchestrator`")
	}
	env := &envtest.Environment{CRDDirectoryPaths: []string{"../../config/crd/bases"}, CRDs: standIns, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	return c
}

func reconcileEnv(t *testing.T, c client.Client, env *paasv1beta1.Environment) error {
	t.Helper()
	r := &EnvironmentReconciler{Client: c, Config: validConfig()}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Name: env.Name})
	return err
}

func createEnv(t *testing.T, c client.Client, id, project string) *paasv1beta1.Environment {
	t.Helper()
	env := &paasv1beta1.Environment{
		Name: "env-" + id,
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: project, EnvironmentID: id},
	}
	require.NoError(t, c.Create(context.Background(), env))
	return env
}

func TestEnvironmentReconciler_bootstrapsNamespaceAndIsolationResources(t *testing.T) {
	c := startEnvtest(t)
	env := createEnv(t, c, "e1", "p1")

	require.NoError(t, reconcileEnv(t, c, env))

	ctx := context.Background()
	var ns corev1.Namespace
	require.NoError(t, c.Get(ctx, types.NamespacedName{Name: "env-e1"}, &ns))
	require.Equal(t, "baseline", ns.Labels["pod-security.kubernetes.io/enforce"])
	var policies networkingv1.NetworkPolicyList
	require.NoError(t, c.List(ctx, &policies, client.InNamespace("env-e1")))
	require.Len(t, policies.Items, 9)
	var quota corev1.ResourceQuota
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: "env-e1", Name: "tenant-quota"}, &quota))
	var lr corev1.LimitRange
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: "env-e1", Name: "tenant-defaults"}, &lr))

	var got paasv1beta1.Environment
	require.NoError(t, c.Get(ctx, types.NamespacedName{Name: "env-e1"}, &got))
	require.True(t, got.Status.NamespaceCreated)
	require.True(t, apimeta.IsStatusConditionTrue(got.Status.Conditions, paasv1beta1.ConditionNamespaceReady))
}

func TestEnvironmentReconciler_isIdempotentAndAppliesQuotaOverride(t *testing.T) {
	c := startEnvtest(t)
	env := createEnv(t, c, "e2", "p1")
	require.NoError(t, reconcileEnv(t, c, env))

	ctx := context.Background()
	pods := int32(7)
	require.NoError(t, c.Get(ctx, types.NamespacedName{Name: "env-e2"}, env))
	env.Spec.Quota = &paasv1beta1.EnvironmentQuota{Pods: &pods}
	require.NoError(t, c.Update(ctx, env))

	require.NoError(t, reconcileEnv(t, c, env))
	require.NoError(t, reconcileEnv(t, c, env))

	var quota corev1.ResourceQuota
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: "env-e2", Name: "tenant-quota"}, &quota))
	got := quota.Spec.Hard[corev1.ResourcePods]
	require.Equal(t, int64(7), got.Value())
}

func TestEnvironmentReconciler_refusesNamespaceOwnedByAnotherProject(t *testing.T) {
	c := startEnvtest(t)
	ctx := context.Background()
	require.NoError(t, c.Create(ctx, &corev1.Namespace{
		Name: "env-e3", Labels: map[string]string{paasv1beta1.LabelProjectID: "someone-else"}}))
	env := createEnv(t, c, "e3", "p1")

	err := reconcileEnv(t, c, env)

	require.Error(t, err)
	var got paasv1beta1.Environment
	require.NoError(t, c.Get(ctx, types.NamespacedName{Name: "env-e3"}, &got))
	cond := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionNamespaceReady)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, "NamespaceConflict", cond.Reason)
}

func TestEnvironmentReconciler_ignoresDeletedEnvironment(t *testing.T) {
	c := startEnvtest(t)

	err := reconcileEnv(t, c, &paasv1beta1.Environment{Name: "env-gone"})

	require.NoError(t, err)
}

func deleteEnv(t *testing.T, c client.Client, name string) {
	t.Helper()
	var env paasv1beta1.Environment
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: name}, &env))
	require.NoError(t, c.Delete(context.Background(), &env))
}

func TestEnvironmentReconciler_addsCleanupFinalizer(t *testing.T) {
	c := startEnvtest(t)
	env := createEnv(t, c, "e4", "p1")

	require.NoError(t, reconcileEnv(t, c, env))

	var got paasv1beta1.Environment
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: "env-e4"}, &got))
	require.Contains(t, got.Finalizers, paasv1beta1.EnvironmentFinalizer)
}

func TestEnvironmentReconciler_deletesNamespaceWhenEnvironmentIsDeleted(t *testing.T) {
	c := startEnvtest(t)
	ctx := context.Background()
	env := createEnv(t, c, "e5", "p1")
	require.NoError(t, reconcileEnv(t, c, env))
	deleteEnv(t, c, "env-e5")

	require.NoError(t, reconcileEnv(t, c, env))

	// envtest has no namespace controller, so the Namespace stays Terminating.
	var ns corev1.Namespace
	require.NoError(t, c.Get(ctx, types.NamespacedName{Name: "env-e5"}, &ns))
	require.False(t, ns.DeletionTimestamp.IsZero())
	var got paasv1beta1.Environment
	err := c.Get(ctx, types.NamespacedName{Name: "env-e5"}, &got)
	require.True(t, apierrors.IsNotFound(err), "finalizer should be released, got %v", err)
}

func TestEnvironmentReconciler_keepsNamespaceOwnedByAnotherProjectOnDelete(t *testing.T) {
	c := startEnvtest(t)
	ctx := context.Background()
	env := createEnv(t, c, "e6", "p1")
	require.NoError(t, reconcileEnv(t, c, env))
	var ns corev1.Namespace
	require.NoError(t, c.Get(ctx, types.NamespacedName{Name: "env-e6"}, &ns))
	ns.Labels[paasv1beta1.LabelProjectID] = "someone-else"
	require.NoError(t, c.Update(ctx, &ns))
	deleteEnv(t, c, "env-e6")

	require.NoError(t, reconcileEnv(t, c, env))

	require.NoError(t, c.Get(ctx, types.NamespacedName{Name: "env-e6"}, &ns))
	require.True(t, ns.DeletionTimestamp.IsZero())
	var got paasv1beta1.Environment
	require.True(t, apierrors.IsNotFound(c.Get(ctx, types.NamespacedName{Name: "env-e6"}, &got)))
}

func TestEnvironmentReconciler_releasesFinalizerWhenNamespaceIsAlreadyGone(t *testing.T) {
	c := startEnvtest(t)
	ctx := context.Background()
	env := createEnv(t, c, "e7", "p1")
	// Finalizer present but Namespace never created (e.g. reconcile failed earlier).
	var cur paasv1beta1.Environment
	require.NoError(t, c.Get(ctx, types.NamespacedName{Name: "env-e7"}, &cur))
	cur.Finalizers = []string{paasv1beta1.EnvironmentFinalizer}
	require.NoError(t, c.Update(ctx, &cur))
	deleteEnv(t, c, "env-e7")

	require.NoError(t, reconcileEnv(t, c, env))

	var got paasv1beta1.Environment
	require.True(t, apierrors.IsNotFound(c.Get(ctx, types.NamespacedName{Name: "env-e7"}, &got)))
}

func TestEnvironmentReconciler_reservesQuotaForDatabasesInTheNamespace(t *testing.T) {
	// Arrange
	c := startEnvtest(t)
	env := createEnv(t, c, "e3", "p1")
	require.NoError(t, reconcileEnv(t, c, env))
	ctx := context.Background()
	db := &paasv1beta1.Database{
		Name: "db-1", Namespace: "env-e3", Labels: map[string]string{
			paasv1beta1.LabelProjectID: "p1", paasv1beta1.LabelEnvironmentID: "e3",
		},
		Spec: paasv1beta1.DatabaseSpec{Name: "d", DisplayName: "d", Version: "17", Plan: paasv1beta1.DatabasePlanNano, StorageGB: 5},
	}
	require.NoError(t, c.Create(ctx, db))

	// Act
	require.NoError(t, reconcileEnv(t, c, env))

	// Assert
	var quota corev1.ResourceQuota
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: "env-e3", Name: "tenant-quota"}, &quota))
	pvc := quota.Spec.Hard[corev1.ResourcePersistentVolumeClaims]
	require.Equal(t, int64(1), pvc.Value())
}

func TestEnvironmentReconciler_reservesQuotaForVolumesInTheNamespace(t *testing.T) {
	// Arrange
	c := startEnvtest(t)
	env := createEnv(t, c, "e8", "p1")
	require.NoError(t, reconcileEnv(t, c, env))
	ctx := context.Background()
	vol := &paasv1beta1.Volume{
		Name: "vol-1", Namespace: "env-e8",
		Spec: paasv1beta1.VolumeSpec{Name: "uploads", DisplayName: "uploads", SizeGB: 10, DeletionProtection: true},
	}
	require.NoError(t, c.Create(ctx, vol))

	// Act
	require.NoError(t, reconcileEnv(t, c, env))

	// Assert
	var quota corev1.ResourceQuota
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: "env-e8", Name: "tenant-quota"}, &quota))
	pvc, storage := quota.Spec.Hard[corev1.ResourcePersistentVolumeClaims], quota.Spec.Hard[corev1.ResourceRequestsStorage]
	require.Equal(t, int64(1), pvc.Value())
	require.Equal(t, int64(10)<<30, storage.Value())
}

func TestEnvironmentForDatabase_mapsToTheEnvironmentOfTheNamespace(t *testing.T) {
	db := &paasv1beta1.Database{Name: "db-1", Namespace: "env-e1"}

	reqs := environmentForDatabase(context.Background(), db)

	require.Equal(t, []reconcile.Request{{Name: "env-e1"}}, reqs)
}

func TestEnvironmentReconciler_appliesAndRevertsTheFunctionGatewayPolicyWhenKnativeIsEnabled(t *testing.T) {
	// Arrange
	c := startEnvtest(t, standInCRD(CiliumNetworkPolicyGVK, "ciliumnetworkpolicies", false))
	env := createEnv(t, c, "e1", "p1")
	cfg := validConfig()
	cfg.KnativeEnabled = true
	r := &EnvironmentReconciler{Client: c, Config: cfg}
	ctx := context.Background()
	key := types.NamespacedName{Namespace: "env-e1", Name: "allow-egress-to-own-functions"}

	// Act
	_, err := r.Reconcile(ctx, reconcile.Request{Name: env.Name})
	require.NoError(t, err)
	got := &unstructured.Unstructured{}
	got.SetGroupVersionKind(CiliumNetworkPolicyGVK)
	require.NoError(t, c.Get(ctx, key, got))
	require.NoError(t, unstructured.SetNestedField(got.Object, map[string]any{}, "spec", "egress"))
	require.NoError(t, c.Update(ctx, got))
	_, err = r.Reconcile(ctx, reconcile.Request{Name: env.Name})

	// Assert
	require.NoError(t, err)
	reverted := &unstructured.Unstructured{}
	reverted.SetGroupVersionKind(CiliumNetworkPolicyGVK)
	require.NoError(t, c.Get(ctx, key, reverted))
	egress, _, _ := unstructured.NestedSlice(reverted.Object, "spec", "egress")
	require.Len(t, egress, 1, "a manual edit inside a tenant Namespace is reverted")
}

func readyCondition(t *testing.T, c client.Client, name string) *metav1.Condition {
	t.Helper()
	var env paasv1beta1.Environment
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: name}, &env))
	return apimeta.FindStatusCondition(env.Status.Conditions, paasv1beta1.ConditionNamespaceReady)
}

func TestEnvironmentReconciler_staysNotReadyWhileTheIsolationPoliciesAreMissing(t *testing.T) {
	// Arrange
	c := startBareEnvtest(t)
	env := createEnv(t, c, "e1", "p1")
	r := &EnvironmentReconciler{Client: c, Config: validConfig()}

	// Act
	res, err := r.Reconcile(context.Background(), reconcile.Request{Name: env.Name})

	// Assert
	require.NoError(t, err)
	require.NotZero(t, res.RequeueAfter, "the Environment is retried once the policies are installed")
	cond := readyCondition(t, c, env.Name)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, "IsolationMissing", cond.Reason)
	require.Contains(t, cond.Message, "require-gvisor-runtimeclass")
	var ns corev1.Namespace
	require.True(t, apierrors.IsNotFound(c.Get(context.Background(), types.NamespacedName{Name: "env-e1"}, &ns)), "no Namespace is created without the policies")
}

func TestEnvironmentReconciler_turnsReadyOnceThePoliciesAreInstalled(t *testing.T) {
	// Arrange
	c := startBareEnvtest(t)
	env := createEnv(t, c, "e1", "p1")
	r := &EnvironmentReconciler{Client: c, Config: validConfig()}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Name: env.Name})
	require.NoError(t, err)

	// Act
	orchestratortest.InstallIsolationPolicies(t, c, IsolationPolicies)
	_, err = r.Reconcile(context.Background(), reconcile.Request{Name: env.Name})

	// Assert
	require.NoError(t, err)
	require.Equal(t, metav1.ConditionTrue, readyCondition(t, c, env.Name).Status)
}

func TestEnvironmentReconciler_refusesABindingThatOnlyWarns(t *testing.T) {
	// Arrange
	c := startEnvtest(t)
	ctx := context.Background()
	var binding admissionregistrationv1.ValidatingAdmissionPolicyBinding
	require.NoError(t, c.Get(ctx, types.NamespacedName{Name: "restrict-build-trigger"}, &binding))
	binding.Spec.ValidationActions = []admissionregistrationv1.ValidationAction{admissionregistrationv1.Warn, admissionregistrationv1.Audit}
	require.NoError(t, c.Update(ctx, &binding))
	env := createEnv(t, c, "e1", "p1")

	// Act
	_, err := (&EnvironmentReconciler{Client: c, Config: validConfig()}).Reconcile(ctx, reconcile.Request{Name: env.Name})

	// Assert
	require.NoError(t, err)
	cond := readyCondition(t, c, env.Name)
	require.Equal(t, "IsolationMissing", cond.Reason)
	require.Contains(t, cond.Message, "restrict-build-trigger")
	require.Contains(t, cond.Message, "does not deny")
}

func TestEnvironmentReconciler_notesAPolicyDeletedAfterTheEnvironmentWasReady(t *testing.T) {
	// Arrange
	c := startEnvtest(t)
	ctx := context.Background()
	env := createEnv(t, c, "e1", "p1")
	clock := time.Now()
	r := &EnvironmentReconciler{Client: c, Config: validConfig()}
	r.isolationChecker().nowFunc = func() time.Time { return clock }
	_, err := r.Reconcile(ctx, reconcile.Request{Name: env.Name})
	require.NoError(t, err)
	require.Equal(t, metav1.ConditionTrue, readyCondition(t, c, env.Name).Status)
	require.NoError(t, c.Delete(ctx, &admissionregistrationv1.ValidatingAdmissionPolicyBinding{ObjectMeta: metav1.ObjectMeta{Name: "require-restricted-pod-security"}}))

	// Act
	clock = clock.Add(2 * isolationRecheckInterval)
	_, err = r.Reconcile(ctx, reconcile.Request{Name: env.Name})

	// Assert
	require.NoError(t, err)
	cond := readyCondition(t, c, env.Name)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, "IsolationMissing", cond.Reason)
}
