package routing

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// startEnvtest boots a real kube-apiserver/etcd (no Docker). It skips when
// KUBEBUILDER_ASSETS is unset; run via `make test-routing-controller`.
func startEnvtest(t *testing.T) client.Client {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; run `make test-routing-controller`")
	}
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{"../../config/crd/bases"},
		CRDs:                  []*apiextensionsv1.CustomResourceDefinition{looseCRD(traefikIngressRouteGVK, "ingressroutes"), looseCRD(certManagerCertificateGVK, "certificates")},
		ErrorIfCRDPathMissing: true,
	}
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

// looseCRD stands in for a third-party CRD (Traefik, cert-manager) that is not
// vendored here: it accepts any spec and status, with no status subresource so
// a test can play the owning controller by updating the whole object.
func looseCRD(gvk schema.GroupVersionKind, plural string) *apiextensionsv1.CustomResourceDefinition {
	return &apiextensionsv1.CustomResourceDefinition{
		Name: plural + "." + gvk.Group,
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group: gvk.Group,
			Names: apiextensionsv1.CustomResourceDefinitionNames{Kind: gvk.Kind, ListKind: gvk.Kind + "List", Plural: plural, Singular: plural},
			Scope: apiextensionsv1.NamespaceScoped,
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{
				Name: gvk.Version, Served: true, Storage: true,
				Schema: &apiextensionsv1.CustomResourceValidation{OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{
					Type:                   "object",
					XPreserveUnknownFields: new(true),
				}},
			}},
		},
	}
}

func TestCustomDomainReconciler_realAPIServerEnforcesTheCRDAndRunsTheWholeLifecycle(t *testing.T) {
	// Arrange
	c := startEnvtest(t)
	ctx := context.Background()
	require.NoError(t, c.Create(ctx, &corev1.Namespace{Name: drNamespace}))
	app := &paasv1beta1.Application{
		Namespace: drNamespace, Name: drApp,
		Spec: paasv1beta1.ApplicationSpec{Name: "web", Kind: paasv1beta1.ApplicationKindWeb, DisplayName: "web"},
	}
	require.NoError(t, c.Create(ctx, app))
	app.Status.Route = serviceRoute
	require.NoError(t, c.Status().Update(ctx, app))

	// Act / Assert: the CRD refuses a hostname that could break out of the Host(`...`) rule
	evil := drDomain(func(d *paasv1beta1.CustomDomain) { d.Spec.Hostname = "a`) || Host(`b" })
	evil.UID, evil.Generation = "", 0
	require.Error(t, c.Create(ctx, evil))

	d := drDomain(nil)
	d.UID, d.Generation = "", 0
	require.NoError(t, c.Create(ctx, d))
	r := &CustomDomainReconciler{Client: c}
	reconcileOnce := func() {
		t.Helper()
		_, err := r.Reconcile(ctx, reconcile.Request{Namespace: drNamespace, Name: drName})
		require.NoError(t, err)
	}

	// Act: first pass requests the certificate
	reconcileOnce()

	// Assert
	cert := newCertificate()
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(d), cert))
	require.Error(t, c.Get(ctx, client.ObjectKeyFromObject(d), newIngressRoute()), "no route before the certificate is ready")

	// Act: cert-manager issues it
	require.NoError(t, unstructured.SetNestedSlice(cert.Object, []any{map[string]any{"type": "Ready", "status": "True"}}, "status", "conditions"))
	require.NoError(t, unstructured.SetNestedField(cert.Object, time.Now().UTC().Add(90*24*time.Hour).Format(time.RFC3339), "status", "notAfter"))
	require.NoError(t, c.Update(ctx, cert))
	reconcileOnce()

	// Assert: route exists and the status is written through the real status subresource
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(d), newIngressRoute()))
	var got paasv1beta1.CustomDomain
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(d), &got))
	require.Empty(t, got.Finalizers)
	require.NotNil(t, condition(&got, paasv1beta1.ConditionRouteReady))
	require.Equal(t, metav1.ConditionTrue, condition(&got, paasv1beta1.ConditionRouteReady).Status)
	require.NotNil(t, got.Status.Certificate.NotAfter)

	// Assert: the hostname is immutable
	got.Spec.Hostname = "other.example.com"
	require.Error(t, c.Update(ctx, &got))

	// Act: delete. envtest runs no garbage collector, so the children stay; what
	// matters is that they are owned (the real GC removes them) and that the
	// reconciler does not resurrect anything.
	require.NoError(t, c.Delete(ctx, d))
	reconcileOnce()

	// Assert
	require.Error(t, c.Get(ctx, client.ObjectKeyFromObject(d), &paasv1beta1.CustomDomain{}))
	for _, o := range []*unstructured.Unstructured{newIngressRoute(), newCertificate()} {
		require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(d), o))
		require.Len(t, o.GetOwnerReferences(), 1)
		require.Equal(t, d.Name, o.GetOwnerReferences()[0].Name)
	}
}
