package orchestrator

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// startFunctionEnvtest boots a real kube-apiserver with the paas CRDs plus
// minimal stand-ins for Knative Serving and Traefik, which are not vendored.
func startFunctionEnvtest(t *testing.T) client.Client {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; run `make test-orchestrator`")
	}
	env := &envtest.Environment{
		CRDDirectoryPaths: []string{"../../config/crd/bases"},
		CRDs: []*apiextensionsv1.CustomResourceDefinition{
			standInCRD(FunctionConfigurationGVK, "configurations", true),
			standInCRD(FunctionRevisionGVK, "revisions", true),
			standInCRD(TraefikIngressRouteGVK, "ingressroutes", false),
			standInCRD(TraefikMiddlewareGVK, "middlewares", false),
		},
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

// standInCRD accepts any spec and status. withStatus gives it a status
// subresource, as Knative's CRDs have, so a test can play the Knative
// controller without bumping the generation it just observed.
func standInCRD(gvk schema.GroupVersionKind, plural string, withStatus bool) *apiextensionsv1.CustomResourceDefinition {
	version := apiextensionsv1.CustomResourceDefinitionVersion{
		Name: gvk.Version, Served: true, Storage: true,
		Schema: &apiextensionsv1.CustomResourceValidation{OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{
			Type:                   "object",
			XPreserveUnknownFields: new(true),
		}},
	}
	if withStatus {
		version.Subresources = &apiextensionsv1.CustomResourceSubresources{Status: &apiextensionsv1.CustomResourceSubresourceStatus{}}
	}
	return &apiextensionsv1.CustomResourceDefinition{
		Name: plural + "." + gvk.Group,
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group:    gvk.Group,
			Names:    apiextensionsv1.CustomResourceDefinitionNames{Kind: gvk.Kind, ListKind: gvk.Kind + "List", Plural: plural, Singular: plural},
			Scope:    apiextensionsv1.NamespaceScoped,
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{version},
		},
	}
}

func TestFunctionReconciler_realAPIServerAcceptsTheObjectsAndFollowsKnativeToReady(t *testing.T) {
	// Arrange
	c := startFunctionEnvtest(t)
	ctx := context.Background()
	require.NoError(t, c.Create(ctx, &corev1.Namespace{Name: fnNamespace}))
	fn := testFunction()
	fn.UID, fn.Generation, fn.ResourceVersion = "", 0, ""
	fn.Spec.DisplayName = "hello"
	fn.Labels[paasv1beta1.LabelHostname] = "hello-p1"
	require.NoError(t, c.Create(ctx, fn))
	ver := testFunctionVersion()
	ver.Name, ver.Spec.BuildRef = fnVerA, fnBuildID
	require.NoError(t, c.Create(ctx, ver))
	build := &paasv1beta1.Build{
		Name: fnBuildID, Namespace: fnNamespace,
		Spec: paasv1beta1.BuildSpec{
			Destination: paasv1beta1.BuildDestination{Repository: "fn"},
			Source:      paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: fnImage},
		},
	}
	require.NoError(t, c.Create(ctx, build))
	build.Status = paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseSucceeded, ImageRef: fnImage}
	require.NoError(t, c.Status().Update(ctx, build))
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: fnNamespace, Name: fnName}, fn))
	fn.Spec.ActiveVersionRef = fnVerA
	require.NoError(t, c.Update(ctx, fn))
	r := &FunctionReconciler{
		Client: c,
		Config: Config{KnativeEnabled: true, WorkloadIdentityAudience: testAudience, AppsBaseDomain: testAppsDomain, TraefikNamespace: "traefik", WorkloadAuthAddress: "http://workload-auth.platform.svc"},
	}
	key := types.NamespacedName{Namespace: fnNamespace, Name: fnName}

	// Act: the first pass writes the Configuration and waits for Knative
	_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})

	// Assert
	require.NoError(t, err)
	cfg := &unstructured.Unstructured{}
	cfg.SetGroupVersionKind(FunctionConfigurationGVK)
	require.NoError(t, c.Get(ctx, key, cfg))
	require.Equal(t, fnName+"-"+fnVerA, mustNested(t, cfg, unstructured.NestedString, "spec", "template", "metadata", "name"))
	require.NoError(t, c.Get(ctx, key, fn))
	require.Equal(t, metav1.ConditionFalse, condition(fn, paasv1beta1.ConditionFunctionReady).Status)

	// Act: Knative reports the Revision ready
	require.NoError(t, unstructured.SetNestedField(cfg.Object, map[string]any{
		"observedGeneration":      cfg.GetGeneration(),
		"latestReadyRevisionName": fnName + "-" + fnVerA,
		"conditions":              []any{map[string]any{"type": "Ready", "status": "True"}},
	}, "status"))
	require.NoError(t, c.Status().Update(ctx, cfg))
	_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: key})

	// Assert
	require.NoError(t, err)
	require.NoError(t, c.Get(ctx, key, fn))
	require.Equal(t, fnVerA, fn.Status.CurrentVersionRef)
	require.Equal(t, metav1.ConditionTrue, condition(fn, paasv1beta1.ConditionFunctionReady).Status)
	var stored paasv1beta1.FunctionVersion
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: fnNamespace, Name: fnVerA}, &stored))
	require.Equal(t, paasv1beta1.FunctionVersionReady, stored.Status.Phase)
	// Act: Knative publishes the Revision's Service, so routing can follow
	require.NoError(t, c.Create(ctx, &corev1.Service{
		Namespace: fnNamespace, Name: fnName + "-" + fnVerA,
		Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80}}},
	}))
	_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: key})

	// Assert: the real API server accepts the routes, middlewares and gateway Service
	require.NoError(t, err)
	var gateway corev1.Service
	require.NoError(t, c.Get(ctx, key, &gateway))
	require.Equal(t, corev1.ServiceTypeExternalName, gateway.Spec.Type)
	for _, name := range []string{fnName, fnName + "-internal"} {
		route := &unstructured.Unstructured{}
		route.SetGroupVersionKind(TraefikIngressRouteGVK)
		require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: fnNamespace, Name: name}, route), name)
	}
}
