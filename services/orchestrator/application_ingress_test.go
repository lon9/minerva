package orchestrator

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const testHostLabel = "web-3fa9c1"

func withHostname(label string) func(*paasv1beta1.Application) {
	return func(a *paasv1beta1.Application) { a.Labels[paasv1beta1.LabelHostname] = label }
}

func ingressRoute() *unstructured.Unstructured {
	r := &unstructured.Unstructured{}
	r.SetGroupVersionKind(TraefikIngressRouteGVK)
	return r
}

func TestApplicationReconciler_routesTheDefaultHostnameToTheServiceOnTheAppsEntryPoint(t *testing.T) {
	// Arrange
	h := newHarness(t, false, appWith(relA, withHostname(testHostLabel)), releaseNamed(relA, "", nil), imageBuild())

	// Act
	h.reconcile()

	// Assert
	route := ingressRoute()
	h.get(route, testAppName)
	entryPoints, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "entryPoints")
	require.Equal(t, []string{"apps"}, entryPoints)
	_, hasTLS, _ := unstructured.NestedMap(route.Object, "spec", "tls")
	require.True(t, hasTLS, "TLS is the Traefik default wildcard certificate: tls must be present and empty")
	routes, _, _ := unstructured.NestedSlice(route.Object, "spec", "routes")
	require.Len(t, routes, 1)
	rule := routes[0].(map[string]any)
	require.Equal(t, "Host(`web-3fa9c1.apps.example.com`)", rule["match"])
	services := rule["services"].([]any)
	require.Len(t, services, 1)
	svc := services[0].(map[string]any)
	require.Equal(t, testAppName, svc["name"])
	require.Equal(t, "Service", svc["kind"])
	require.Equal(t, route.GetOwnerReferences()[0].Name, testAppName)
	require.Equal(t, "web-3fa9c1.apps.example.com", h.app().Status.Hostname)
}

func TestApplicationReconciler_routesCanaryTrafficThroughFlaggersTraefikService(t *testing.T) {
	h := newHarness(t, true, appWith(relA, withHostname(testHostLabel)), releaseNamed(relA, "", canaryStrategy), imageBuild())

	h.reconcile()

	route := ingressRoute()
	h.get(route, testAppName)
	routes, _, _ := unstructured.NestedSlice(route.Object, "spec", "routes")
	svc := routes[0].(map[string]any)["services"].([]any)[0].(map[string]any)
	require.Equal(t, "TraefikService", svc["kind"])
	require.Equal(t, testAppName, svc["name"])
}

func TestApplicationReconciler_createsNoRouteForAnApplicationWithoutAHostname(t *testing.T) {
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild())

	h.reconcile()

	require.False(t, h.exists(ingressRoute(), testAppName))
	require.Empty(t, h.app().Status.Hostname)
}

func TestApplicationReconciler_recordsTheHostnameEvenBeforeAnyReleaseIsActive(t *testing.T) {
	h := newHarness(t, false, appWith("", withHostname(testHostLabel)))

	h.reconcile()

	require.Equal(t, "web-3fa9c1.apps.example.com", h.app().Status.Hostname)
	require.False(t, h.exists(ingressRoute(), testAppName), "nothing to route to yet")
}

func TestApplicationReconciler_theYoungerOfTwoApplicationsClaimingAHostnameIsMarkedHostnameConflict(t *testing.T) {
	// Arrange: an older Application in another Environment already owns the hostname
	older := appWith(relA, withHostname(testHostLabel))
	older.Namespace = "env-other"
	older.Name = "app-older"
	older.CreationTimestamp.Time = fixedNow.Add(-time.Hour)
	younger := appWith(relA, withHostname(testHostLabel))
	younger.CreationTimestamp.Time = fixedNow
	h := newHarness(t, false, younger, older, releaseNamed(relA, "", nil), imageBuild())

	// Act
	h.reconcile()

	// Assert
	app := h.app()
	reason, status := readyReason(app.Status.Conditions)
	require.Equal(t, reasonHostnameConflict, reason)
	require.Equal(t, "False", string(status))
	require.False(t, h.exists(ingressRoute(), testAppName), "the loser must not steal the route")
	require.Empty(t, app.Status.Hostname)
}

func TestApplicationReconciler_theOlderOfTwoApplicationsClaimingAHostnameKeepsItsRoute(t *testing.T) {
	older := appWith(relA, withHostname(testHostLabel))
	older.CreationTimestamp.Time = fixedNow.Add(-time.Hour)
	younger := appWith(relA, withHostname(testHostLabel))
	younger.Namespace = "env-other"
	younger.Name = "app-younger"
	younger.CreationTimestamp.Time = fixedNow
	h := newHarness(t, false, older, younger, releaseNamed(relA, "", nil), imageBuild())

	h.reconcile()

	require.True(t, h.exists(ingressRoute(), testAppName))
	require.Equal(t, "web-3fa9c1.apps.example.com", h.app().Status.Hostname)
}

func TestApplicationReconciler_publishesTheServiceAsStatusRouteForARollingUpdate(t *testing.T) {
	// Arrange
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild(),
		releaseNamed(relB, "", func(s *paasv1beta1.ReleaseSpec) { s.Container.Port = 9090 }))

	// Act
	h.reconcile()

	// Assert: published even without a default hostname; the default mode is IAM (ADR-0122)
	require.Equal(t, &paasv1beta1.WorkloadRoute{Kind: "Service", Name: testAppName, Port: h.release(relA).Spec.Container.Port, Middlewares: iamChain}, h.app().Status.Route)

	// Act: the active Release changes port
	app := h.app()
	app.Spec.ActiveReleaseRef = relB
	require.NoError(t, h.c.Update(context.Background(), app))
	h.reconcile()

	// Assert
	require.Equal(t, int32(9090), h.app().Status.Route.Port)
}

func TestApplicationReconciler_publishesTheTraefikServiceAsStatusRouteForACanaryRelease(t *testing.T) {
	h := newHarness(t, true, appWith(relA, nil), releaseNamed(relA, "", canaryStrategy), imageBuild())

	h.reconcile()

	route := h.app().Status.Route
	require.NotNil(t, route)
	require.Equal(t, "TraefikService", route.Kind)
	require.Equal(t, testAppName, route.Name)
	require.Equal(t, h.release(relA).Spec.Container.Port, route.Port)
}

func TestApplicationReconciler_publishesNoStatusRouteForAWorker(t *testing.T) {
	h := newHarness(t, false,
		appWith(relA, func(a *paasv1beta1.Application) { a.Spec.Kind = paasv1beta1.ApplicationKindWorker }),
		releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) {
			s.Container = paasv1beta1.ContainerSpec{Command: []string{"consume"}}
		}),
		imageBuild())

	h.reconcile()

	require.Nil(t, h.app().Status.Route)
}

func TestApplicationReconciler_aDeletedHostnameClaimantWakesTheApplicationsStillClaimingThatHostname(t *testing.T) {
	// Arrange
	waiting := appWith(relA, withHostname(testHostLabel))
	unrelated := appWith(relA, withHostname("another-host"))
	unrelated.Name = "app-unrelated"
	h := newHarness(t, false, waiting, unrelated)
	r := &ApplicationReconciler{Client: h.c}
	deleted := appWith(relA, withHostname(testHostLabel))
	deleted.Name, deleted.Namespace = "app-deleted", "env-gone"

	// Act
	got := r.hostnameClaimantToApplicationRequests(context.Background(), deleted)

	// Assert
	require.Equal(t, []reconcile.Request{{Namespace: testNS, Name: testAppName}}, got)
}

func TestApplicationReconciler_findsHostnameClaimantsThroughTheFieldIndexWhenRegistered(t *testing.T) {
	// Arrange: the fake client rejects a MatchingFields list for a field that has no index,
	// so this only passes when the lookup goes through ApplicationHostnameIndex.
	scheme := runtime.NewScheme()
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	older := appWith(relA, withHostname(testHostLabel))
	younger := appWith(relA, withHostname(testHostLabel))
	younger.Name = "app-younger"
	younger.CreationTimestamp = metav1.NewTime(older.CreationTimestamp.Add(time.Minute))
	other := appWith(relA, withHostname("another-host"))
	other.Name = "app-other"
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(older, younger, other).
		WithIndex(&paasv1beta1.Application{}, ApplicationHostnameIndex, applicationHostnameIndexer).Build()
	r := &ApplicationReconciler{Client: c, HostnameIndexed: true}

	// Act
	loses, err := r.losesHostname(context.Background(), younger)
	wakes := r.hostnameClaimantToApplicationRequests(context.Background(), younger)

	// Assert
	require.NoError(t, err)
	require.True(t, loses)
	require.ElementsMatch(t, []reconcile.Request{
		{Namespace: older.Namespace, Name: older.Name}, {Namespace: younger.Namespace, Name: younger.Name},
	}, wakes)
}
