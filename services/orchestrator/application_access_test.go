package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// publicChain is what every Application's public route starts with: the middleware that blanks
// a caller-supplied X-Minerva-Principal-Id (IMP-12, CF-02), and ends with the one that drops the
// platform token `applications proxy` sends (ADR-0163).
var publicChain = []string{testAppName + "-noprincipal", testAppName + "-notoken"}

// iamChain is the middleware chain of an IAM-mode Application's public route
// (ADR-0122): the principal blanking, the ForwardAuth hop, then the one that drops Authorization.
var iamChain = []string{testAppName + "-noprincipal", testAppName + "-auth", testAppName + "-headers", testAppName + "-notoken"}

func withAccess(auth paasv1beta1.ApplicationAuth) func(*paasv1beta1.Application) {
	return func(a *paasv1beta1.Application) {
		a.Labels[paasv1beta1.LabelHostname] = testHostLabel
		a.Spec.Access = &paasv1beta1.ApplicationAccess{Auth: auth}
	}
}

func middleware() *unstructured.Unstructured {
	m := &unstructured.Unstructured{}
	m.SetGroupVersionKind(TraefikMiddlewareGVK)
	return m
}

func ruleMiddlewares(t *testing.T, route *unstructured.Unstructured) []any {
	t.Helper()
	routes, _, _ := unstructured.NestedSlice(route.Object, "spec", "routes")
	require.Len(t, routes, 1)
	got, _ := routes[0].(map[string]any)["middlewares"].([]any)
	return got
}

func TestApplicationReconciler_iamModeForwardsAuthThenDropsTheBearerToken(t *testing.T) {
	// Arrange: access unset means IAM
	h := newHarness(t, false, appWith(relA, withHostname(testHostLabel)), releaseNamed(relA, "", nil), imageBuild())

	// Act
	h.reconcile()

	// Assert
	auth := middleware()
	h.get(auth, testAppName+"-auth")
	address, _, _ := unstructured.NestedString(auth.Object, "spec", "forwardAuth", "address")
	require.Equal(t, testWorkloadAuthAddress+"/application/projects/p1", address, "the Project id rides in the path so the check is against the Application's own Project")
	headers, _, _ := unstructured.NestedStringSlice(auth.Object, "spec", "forwardAuth", "authResponseHeaders")
	require.Equal(t, []string{"X-Minerva-Principal-Id"}, headers)
	trust, found, _ := unstructured.NestedBool(auth.Object, "spec", "forwardAuth", "trustForwardHeader")
	require.True(t, found, "trustForwardHeader must be set explicitly: Traefik 3.8 warns when it is not")
	require.False(t, trust, "an inbound X-Forwarded-* header must never stand in for the auth call")
	maxBody, _, _ := unstructured.NestedInt64(auth.Object, "spec", "forwardAuth", "maxResponseBodySize")
	require.Equal(t, int64(forwardAuthMaxResponseBodyBytes), maxBody, "the auth response is bounded, not Traefik's unlimited -1")
	require.Equal(t, testAppName, auth.GetOwnerReferences()[0].Name)

	strip := middleware()
	h.get(strip, testAppName+"-headers")
	custom, _, _ := unstructured.NestedMap(strip.Object, "spec", "headers", "customRequestHeaders")
	require.Equal(t, map[string]any{"Authorization": ""}, custom)

	route := ingressRoute()
	h.get(route, testAppName)
	require.Equal(t, []any{map[string]any{"name": iamChain[0]}, map[string]any{"name": iamChain[1]}, map[string]any{"name": iamChain[2]}, map[string]any{"name": iamChain[3]}}, ruleMiddlewares(t, route))

	blank := middleware()
	h.get(blank, testAppName+"-noprincipal")
	principal, _, _ := unstructured.NestedMap(blank.Object, "spec", "headers", "customRequestHeaders")
	require.Equal(t, map[string]any{"X-Minerva-Principal-Id": ""}, principal, "blanked before ForwardAuth sets the verified value")
	require.Equal(t, iamChain, h.app().Status.Route.Middlewares, "a custom domain must apply the same auth chain (ADR-0122 3.)")
}

func TestApplicationReconciler_publicModeOnlyBlanksThePrincipalAndKeepsAuthorization(t *testing.T) {
	h := newHarness(t, false, appWith(relA, withAccess(paasv1beta1.ApplicationAuthPublic)), releaseNamed(relA, "", nil), imageBuild())

	h.reconcile()

	route := ingressRoute()
	h.get(route, testAppName)
	require.Equal(t, []any{map[string]any{"name": publicChain[0]}, map[string]any{"name": publicChain[1]}}, ruleMiddlewares(t, route))
	require.True(t, h.exists(middleware(), testAppName+"-noprincipal"))
	require.False(t, h.exists(middleware(), testAppName+"-auth"))
	require.False(t, h.exists(middleware(), testAppName+"-headers"), "a PUBLIC Application receives Authorization for its own auth")
	require.Equal(t, publicChain, h.app().Status.Route.Middlewares)
}

func TestApplicationReconciler_iamModeAppliesToCanaryRoutesToo(t *testing.T) {
	h := newHarness(t, true, appWith(relA, withAccess(paasv1beta1.ApplicationAuthIAM)), releaseNamed(relA, "", canaryStrategy), imageBuild())

	h.reconcile()

	route := ingressRoute()
	h.get(route, testAppName)
	require.Len(t, ruleMiddlewares(t, route), 4)
	require.Equal(t, "TraefikService", h.app().Status.Route.Kind)
	require.Equal(t, iamChain, h.app().Status.Route.Middlewares)
}

func TestApplicationReconciler_switchingToPublicRemovesTheAuthHopAndSwitchingBackRestoresIt(t *testing.T) {
	// Arrange
	h := newHarness(t, false, appWith(relA, withAccess(paasv1beta1.ApplicationAuthIAM)), releaseNamed(relA, "", nil), imageBuild())
	h.reconcile()
	setAuth := func(auth paasv1beta1.ApplicationAuth) {
		app := h.app()
		app.Spec.Access.Auth = auth
		require.NoError(t, h.c.Update(context.Background(), app))
		h.reconcile()
	}

	// Act
	setAuth(paasv1beta1.ApplicationAuthPublic)

	// Assert
	route := ingressRoute()
	h.get(route, testAppName)
	require.Equal(t, []any{map[string]any{"name": publicChain[0]}, map[string]any{"name": publicChain[1]}}, ruleMiddlewares(t, route))
	require.False(t, h.exists(middleware(), testAppName+"-auth"))
	require.True(t, h.exists(middleware(), testAppName+"-noprincipal"), "the blanking stays when auth is removed")
	require.Equal(t, publicChain, h.app().Status.Route.Middlewares)

	// Act
	setAuth(paasv1beta1.ApplicationAuthIAM)

	// Assert
	h.get(route, testAppName)
	require.Len(t, ruleMiddlewares(t, route), 4)
	require.True(t, h.exists(middleware(), testAppName+"-auth"))
	require.Equal(t, iamChain, h.app().Status.Route.Middlewares)
}

func TestApplicationReconciler_iamModeWithoutAnAuthAddressPublishesNothing(t *testing.T) {
	// Arrange
	h := newHarness(t, false, appWith(relA, withHostname(testHostLabel)), releaseNamed(relA, "", nil), imageBuild())
	h.workloadAuth = ""

	// Act
	h.reconcile()

	// Assert: fail closed, never a silent fall back to PUBLIC (ADR-0122 4.)
	require.False(t, h.exists(ingressRoute(), testAppName))
	require.Nil(t, h.app().Status.Route)
	ready := apimeta.FindStatusCondition(h.app().Status.Conditions, paasv1beta1.ConditionReady)
	require.NotNil(t, ready)
	require.Equal(t, "False", string(ready.Status))
	require.Equal(t, "AuthUnavailable", ready.Reason)
}

func TestApplicationReconciler_aRouteThatTurnsFailClosedIsWithdrawn(t *testing.T) {
	// Arrange: published while the address is configured
	h := newHarness(t, false, appWith(relA, withHostname(testHostLabel)), releaseNamed(relA, "", nil), imageBuild())
	h.reconcile()
	require.True(t, h.exists(ingressRoute(), testAppName))

	// Act
	h.workloadAuth = ""
	h.reconcile()

	// Assert
	require.False(t, h.exists(ingressRoute(), testAppName))
	require.Nil(t, h.app().Status.Route)
}

func TestApplicationReconciler_publicModeNeedsNoAuthAddress(t *testing.T) {
	h := newHarness(t, false, appWith(relA, withAccess(paasv1beta1.ApplicationAuthPublic)), releaseNamed(relA, "", nil), imageBuild())
	h.workloadAuth = ""

	h.reconcile()

	require.True(t, h.exists(ingressRoute(), testAppName))
	require.NotNil(t, h.app().Status.Route)
}

func TestApplicationReconciler_switchingToIAMClosesThePublicRouteEvenWhenTheRolloutCannotProceed(t *testing.T) {
	// Arrange: published as PUBLIC
	h := newHarness(t, false, appWith(relA, withAccess(paasv1beta1.ApplicationAuthPublic)), releaseNamed(relA, "", nil), imageBuild())
	h.reconcile()
	require.True(t, h.exists(ingressRoute(), testAppName))

	// Act: switch to IAM while the active Release no longer exists
	app := h.app()
	app.Spec.Access.Auth = paasv1beta1.ApplicationAuthIAM
	app.Spec.ActiveReleaseRef = "rel-missing000"
	require.NoError(t, h.c.Update(context.Background(), app))
	h.reconcile()

	// Assert
	require.False(t, h.exists(ingressRoute(), testAppName), "the unauthenticated route must not outlive the switch")
	require.Nil(t, h.app().Status.Route)
}

// The platform token `applications proxy` sends never reaches the Application, whatever the mode: a
// switch to PUBLIC while a proxy is running must not hand the token to the app (ADR-0163).
func TestApplicationReconciler_dropsTheProxyTokenInBothModes(t *testing.T) {
	for _, auth := range []paasv1beta1.ApplicationAuth{paasv1beta1.ApplicationAuthIAM, paasv1beta1.ApplicationAuthPublic} {
		h := newHarness(t, false, appWith(relA, withAccess(auth)), releaseNamed(relA, "", nil), imageBuild())

		h.reconcile()

		drop := middleware()
		h.get(drop, testAppName+"-notoken")
		custom, _, _ := unstructured.NestedMap(drop.Object, "spec", "headers", "customRequestHeaders")
		require.Equal(t, map[string]any{"X-Minerva-Authorization": ""}, custom, auth)
	}
}
