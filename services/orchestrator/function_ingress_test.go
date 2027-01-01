package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	fnHostLabel   = "hello-abc123"
	fnHost        = fnHostLabel + "." + testAppsDomain
	fnAuthAddress = "http://workload-auth.minerva.svc"
)

// servingFunction is a Function whose Version A is active, with the hostname
// label function-admin writes at creation.
func servingFunction(auth paasv1beta1.FunctionAuth, extra ...client.Object) []client.Object {
	objs := fnObjects(fnVerA, extra...)
	fn := objs[0].(*paasv1beta1.Function)
	fn.Labels[paasv1beta1.LabelHostname] = fnHostLabel
	fn.Spec.Invocation.Auth = auth
	return objs
}

func revisionService(version string) *corev1.Service {
	return &corev1.Service{Name: fnName + "-" + version, Namespace: fnNamespace}
}

// reachReady drives the Function to Ready on version, as Knative would.
func (h *fnHarness) reachReady(version string) {
	h.t.Helper()
	h.reconcile()
	h.knativeReports(fnName+"-"+version, "True", "", "")
	h.reconcile()
}

func (h *fnHarness) object(gvk schema.GroupVersionKind, name string) (*unstructured.Unstructured, bool) {
	h.t.Helper()
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(gvk)
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: fnNamespace, Name: name}, o)
	if client.IgnoreNotFound(err) != nil {
		h.t.Fatal(err)
	}
	return o, err == nil
}

func routeRule(t *testing.T, route *unstructured.Unstructured) map[string]any {
	t.Helper()
	return mustNested(t, route, unstructured.NestedSlice, "spec", "routes")[0].(map[string]any)
}

func routeBackend(t *testing.T, route *unstructured.Unstructured) map[string]any {
	t.Helper()
	return routeRule(t, route)["services"].([]any)[0].(map[string]any)
}

func TestFunctionReconciler_publishesTheDefaultHostnameOnTheAppsEntryPoint(t *testing.T) {
	// Arrange
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA))...)

	// Act
	h.reachReady(fnVerA)

	// Assert
	require.Equal(t, fnHost, h.function().Status.Hostname)
	route, ok := h.object(TraefikIngressRouteGVK, fnName)
	require.True(t, ok)
	require.Equal(t, []any{appsEntryPoint}, mustNested(t, route, unstructured.NestedSlice, "spec", "entryPoints"))
	require.Equal(t, "Host(`"+fnHost+"`)", routeRule(t, route)["match"])
	backend := routeBackend(t, route)
	require.Equal(t, fnName+"-"+fnVerA, backend["name"])
	require.Equal(t, "Service", backend["kind"])
	require.EqualValues(t, 80, backend["port"])
	require.Equal(t, map[string]any{}, mustNested(t, route, unstructured.NestedMap, "spec", "tls"))
	require.Equal(t, fnName, route.GetOwnerReferences()[0].Name)
}

func TestFunctionReconciler_tellsTheActivatorWhichRevisionToWake(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA))...)

	h.reachReady(fnVerA)

	headers, ok := h.object(TraefikMiddlewareGVK, fnName+"-headers")
	require.True(t, ok)
	require.Equal(t, map[string]any{
		"Knative-Serving-Namespace": fnNamespace,
		"Knative-Serving-Revision":  fnName + "-" + fnVerA,
	}, mustNested(t, headers, unstructured.NestedMap, "spec", "headers", "customRequestHeaders"))
	route, _ := h.object(TraefikIngressRouteGVK, fnName)
	require.Equal(t, []any{map[string]any{"name": fnName + "-noprincipal"}, map[string]any{"name": fnName + "-ratelimit"}, map[string]any{"name": fnName + "-bodylimit"}, map[string]any{"name": fnName + "-headers"}}, routeRule(t, route)["middlewares"])
}

func TestFunctionReconciler_iamModeForwardsAuthBeforeTheFunctionAndDropsTheBearerToken(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthIAM, revisionService(fnVerA))...)
	h.cfg.WorkloadAuthAddress = fnAuthAddress

	h.reachReady(fnVerA)

	auth, ok := h.object(TraefikMiddlewareGVK, fnName+"-auth")
	require.True(t, ok)
	// The Project id rides in the path so workload-auth checks the Function's own Project.
	require.Equal(t, fnAuthAddress+"/function/projects/p1", mustNested(t, auth, unstructured.NestedString, "spec", "forwardAuth", "address"))
	require.Equal(t, []any{"X-Minerva-Principal-Id"}, mustNested(t, auth, unstructured.NestedSlice, "spec", "forwardAuth", "authResponseHeaders"))
	// Traefik 3.8 warns on both: an inbound X-Forwarded-* header must never stand in for the auth
	// call, and the auth response (headers and a short error) has no business being unbounded.
	require.Equal(t, false, mustNested(t, auth, unstructured.NestedBool, "spec", "forwardAuth", "trustForwardHeader"))
	require.Equal(t, int64(forwardAuthMaxResponseBodyBytes), mustNested(t, auth, unstructured.NestedInt64, "spec", "forwardAuth", "maxResponseBodySize"))
	headers, _ := h.object(TraefikMiddlewareGVK, fnName+"-headers")
	require.Equal(t, "", mustNested(t, headers, unstructured.NestedMap, "spec", "headers", "customRequestHeaders")["Authorization"])
	route, _ := h.object(TraefikIngressRouteGVK, fnName)
	require.Equal(t, []any{map[string]any{"name": fnName + "-noprincipal"}, map[string]any{"name": fnName + "-ratelimit"}, map[string]any{"name": fnName + "-bodylimit"}, map[string]any{"name": fnName + "-auth"}, map[string]any{"name": fnName + "-headers"}}, routeRule(t, route)["middlewares"])
}

func TestFunctionReconciler_defaultsToIAMWhenInvocationAuthIsUnset(t *testing.T) {
	h := newFnHarness(t, servingFunction("", revisionService(fnVerA))...)
	h.cfg.WorkloadAuthAddress = fnAuthAddress

	h.reachReady(fnVerA)

	_, ok := h.object(TraefikMiddlewareGVK, fnName+"-auth")
	require.True(t, ok)
}

func TestFunctionReconciler_publicModeHasNoAuthMiddleware(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA))...)
	h.cfg.WorkloadAuthAddress = fnAuthAddress

	h.reachReady(fnVerA)

	_, ok := h.object(TraefikMiddlewareGVK, fnName+"-auth")
	require.False(t, ok)
}

func TestFunctionReconciler_iamModeWithoutAnAuthServiceIsNotPublished(t *testing.T) {
	// Fail closed: an IAM Function must never be reachable unauthenticated.
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthIAM, revisionService(fnVerA))...)

	h.reachReady(fnVerA)

	_, ok := h.object(TraefikIngressRouteGVK, fnName)
	require.False(t, ok)
}

func TestFunctionReconciler_switchingToPublicRemovesTheAuthMiddleware(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthIAM, revisionService(fnVerA))...)
	h.cfg.WorkloadAuthAddress = fnAuthAddress
	h.reachReady(fnVerA)
	fn := h.function()
	fn.Spec.Invocation.Auth = paasv1beta1.FunctionAuthPublic
	require.NoError(t, h.c.Update(context.Background(), fn))

	h.reconcile()

	_, ok := h.object(TraefikMiddlewareGVK, fnName+"-auth")
	require.False(t, ok)
	route, _ := h.object(TraefikIngressRouteGVK, fnName)
	require.Equal(t, []any{map[string]any{"name": fnName + "-noprincipal"}, map[string]any{"name": fnName + "-ratelimit"}, map[string]any{"name": fnName + "-bodylimit"}, map[string]any{"name": fnName + "-headers"}}, routeRule(t, route)["middlewares"])
}

func TestFunctionReconciler_waitsForTheRevisionServiceBeforeWritingTheRoute(t *testing.T) {
	// Traefik logs "kubernetes service not found" for a route to a Service that
	// does not exist yet (spike S9), so the route follows the Service.
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic)...)
	h.reconcile()
	h.knativeReports(fnName+"-"+fnVerA, "True", "", "")

	res := h.reconcileResult()

	_, ok := h.object(TraefikIngressRouteGVK, fnName)
	require.False(t, ok)
	require.NotZero(t, res.RequeueAfter)
}

func TestFunctionReconciler_keepsRoutingToTheServingRevisionWhileANewOneRollsOut(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA), revisionService(fnVerB))...)
	h.reachReady(fnVerA)
	fn := h.function()
	fn.Spec.ActiveVersionRef = fnVerB
	require.NoError(t, h.c.Update(context.Background(), fn))

	h.reconcile() // B is still preparing

	route, _ := h.object(TraefikIngressRouteGVK, fnName)
	require.Equal(t, fnName+"-"+fnVerA, routeBackend(t, route)["name"])

	h.knativeReports(fnName+"-"+fnVerB, "True", "", "")
	h.reconcile()

	route, _ = h.object(TraefikIngressRouteGVK, fnName)
	require.Equal(t, fnName+"-"+fnVerB, routeBackend(t, route)["name"])
	headers, _ := h.object(TraefikMiddlewareGVK, fnName+"-headers")
	require.Equal(t, fnName+"-"+fnVerB, mustNested(t, headers, unstructured.NestedMap, "spec", "headers", "customRequestHeaders")["Knative-Serving-Revision"])
}

func TestFunctionReconciler_hasNoRouteBeforeAnyVersionServes(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA))...)

	h.reconcile()

	_, ok := h.object(TraefikIngressRouteGVK, fnName)
	require.False(t, ok)
	require.Equal(t, fnHost, h.function().Status.Hostname)
}

func internalGateway(t *testing.T, h *fnHarness) *corev1.Service {
	t.Helper()
	var svc corev1.Service
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: fnNamespace, Name: fnName}, &svc)
	require.NoError(t, err)
	return &svc
}

func TestFunctionReconciler_servesTheInternalHostOnTheClusterOnlyEntryPoint(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA))...)

	h.reachReady(fnVerA)

	route, ok := h.object(TraefikIngressRouteGVK, fnName+"-internal")
	require.True(t, ok)
	require.Equal(t, []any{"fninternal"}, mustNested(t, route, unstructured.NestedSlice, "spec", "entryPoints"))
	require.Equal(t, "Host(`"+fnName+"."+fnNamespace+".svc`)", routeRule(t, route)["match"])
	require.Equal(t, fnName+"-"+fnVerA, routeBackend(t, route)["name"])
	require.Equal(t, int64(80), routeBackend(t, route)["port"])
	_, hasTLS, _ := unstructured.NestedMap(route.Object, "spec", "tls")
	require.False(t, hasTLS)
}

func TestFunctionReconciler_internalRouteNamesTheRevisionButAddsNoAuthHop(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthIAM, revisionService(fnVerA))...)
	h.cfg.WorkloadAuthAddress = fnAuthAddress

	h.reachReady(fnVerA)

	route, _ := h.object(TraefikIngressRouteGVK, fnName+"-internal")
	require.Equal(t, []any{map[string]any{"name": fnName + "-noprincipal"}, map[string]any{"name": fnName + "-headers"}}, routeRule(t, route)["middlewares"])
}

func TestFunctionReconciler_internalRouteIsServedEvenWhenThePublicOneIsWithheld(t *testing.T) {
	// The public route fails closed without an auth service; in-cluster callers
	// are bounded by the Environment's NetworkPolicy, not by workload-auth.
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthIAM, revisionService(fnVerA))...)

	h.reachReady(fnVerA)

	_, public := h.object(TraefikIngressRouteGVK, fnName)
	_, internal := h.object(TraefikIngressRouteGVK, fnName+"-internal")
	require.False(t, public)
	require.True(t, internal)
}

func TestFunctionReconciler_pointsTheInClusterNameAtTheInternalGateway(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA))...)
	h.cfg.TraefikNamespace = "traefik"

	h.reachReady(fnVerA)

	svc := internalGateway(t, h)
	require.Equal(t, corev1.ServiceTypeExternalName, svc.Spec.Type)
	require.Equal(t, "traefik-fn-internal.traefik.svc.cluster.local", svc.Spec.ExternalName)
}

func TestFunctionReconciler_internalRouteFollowsTheServingRevision(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA), revisionService(fnVerB))...)
	h.reachReady(fnVerA)
	fn := h.function()
	fn.Spec.ActiveVersionRef = fnVerB
	require.NoError(t, h.c.Update(context.Background(), fn))
	h.reconcile()
	h.knativeReports(fnName+"-"+fnVerB, "True", "", "")

	h.reconcile()

	route, _ := h.object(TraefikIngressRouteGVK, fnName+"-internal")
	require.Equal(t, fnName+"-"+fnVerB, routeBackend(t, route)["name"])
}

func TestFunctionReconciler_limitsRateAndBodySizeBeforeAnyAuthHop(t *testing.T) {
	// Arrange
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthIAM, revisionService(fnVerA))...)
	h.cfg.WorkloadAuthAddress = fnAuthAddress

	// Act
	h.reachReady(fnVerA)

	// Assert
	rate, ok := h.object(TraefikMiddlewareGVK, fnName+"-ratelimit")
	require.True(t, ok)
	require.Equal(t, int64(functionRateAverage), mustNested(t, rate, unstructured.NestedInt64, "spec", "rateLimit", "average"))
	require.Equal(t, int64(functionRateBurst), mustNested(t, rate, unstructured.NestedInt64, "spec", "rateLimit", "burst"))
	body, ok := h.object(TraefikMiddlewareGVK, fnName+"-bodylimit")
	require.True(t, ok)
	require.Equal(t, int64(functionMaxRequestBodyBytes), mustNested(t, body, unstructured.NestedInt64, "spec", "buffering", "maxRequestBodyBytes"))
	route, _ := h.object(TraefikIngressRouteGVK, fnName)
	names := []string{}
	for _, m := range routeRule(t, route)["middlewares"].([]any) {
		names = append(names, m.(map[string]any)["name"].(string))
	}
	require.Equal(t, []string{fnName + "-noprincipal", fnName + "-ratelimit", fnName + "-bodylimit", fnName + "-auth", fnName + "-headers"}, names)
}

func TestFunctionReconciler_publicModeStillLimitsRateAndBodySize(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA))...)

	h.reachReady(fnVerA)

	_, rateOK := h.object(TraefikMiddlewareGVK, fnName+"-ratelimit")
	_, bodyOK := h.object(TraefikMiddlewareGVK, fnName+"-bodylimit")
	require.True(t, rateOK)
	require.True(t, bodyOK)
}

func TestFunctionReconciler_withheldIAMFunctionLeavesNoLimitMiddlewares(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthIAM, revisionService(fnVerA))...)

	h.reachReady(fnVerA)

	_, rateOK := h.object(TraefikMiddlewareGVK, fnName+"-ratelimit")
	require.False(t, rateOK)
}

func TestFunctionReconciler_publishesTheBackendAndMiddlewareChainForCustomDomains(t *testing.T) {
	// Arrange
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthIAM, revisionService(fnVerA))...)
	h.cfg.WorkloadAuthAddress = fnAuthAddress

	// Act
	h.reachReady(fnVerA)

	// Assert: same backend and same ordered chain as the public IngressRoute
	require.Equal(t, &paasv1beta1.WorkloadRoute{
		Kind: "Service", Name: fnName + "-" + fnVerA, Port: 80,
		Middlewares: []string{fnName + "-noprincipal", fnName + "-ratelimit", fnName + "-bodylimit", fnName + "-auth", fnName + "-headers"},
	}, h.function().Status.Route)
}

func TestFunctionReconciler_routeOfAPublicFunctionHasNoAuthMiddleware(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA))...)

	h.reachReady(fnVerA)

	require.Equal(t, []string{fnName + "-noprincipal", fnName + "-ratelimit", fnName + "-bodylimit", fnName + "-headers"}, h.function().Status.Route.Middlewares)
}

func TestFunctionReconciler_routeMatchesThePublicIngressRouteExactly(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthIAM, revisionService(fnVerA))...)
	h.cfg.WorkloadAuthAddress = fnAuthAddress

	h.reachReady(fnVerA)

	ingress, _ := h.object(TraefikIngressRouteGVK, fnName)
	var chain []string
	for _, m := range routeRule(t, ingress)["middlewares"].([]any) {
		chain = append(chain, m.(map[string]any)["name"].(string))
	}
	route := h.function().Status.Route
	require.Equal(t, chain, route.Middlewares)
	require.Equal(t, routeBackend(t, ingress)["name"], route.Name)
}

func TestFunctionReconciler_routeFollowsTheServingRevisionNotTheRollout(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA), revisionService(fnVerB))...)
	h.reachReady(fnVerA)
	fn := h.function()
	fn.Spec.ActiveVersionRef = fnVerB
	require.NoError(t, h.c.Update(context.Background(), fn))

	h.reconcile() // B is still preparing
	require.Equal(t, fnName+"-"+fnVerA, h.function().Status.Route.Name)

	h.knativeReports(fnName+"-"+fnVerB, "True", "", "")
	h.reconcile()
	require.Equal(t, fnName+"-"+fnVerB, h.function().Status.Route.Name)
}

func TestFunctionReconciler_hasNoRouteStatusBeforeAnyVersionServes(t *testing.T) {
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA))...)

	h.reconcile()

	require.Nil(t, h.function().Status.Route)
}

func TestFunctionReconciler_withdrawsTheRouteWhenIAMIsNoLongerEnforceable(t *testing.T) {
	// Arrange: serving in IAM mode, then the auth hook address is removed
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthIAM, revisionService(fnVerA))...)
	h.cfg.WorkloadAuthAddress = fnAuthAddress
	h.reachReady(fnVerA)
	require.NotNil(t, h.function().Status.Route)
	h.cfg.WorkloadAuthAddress = ""

	// Act
	h.reconcile()

	// Assert: custom domains must stop serving, or they would bypass the auth hop
	require.Nil(t, h.function().Status.Route)
	_, ok := h.object(TraefikIngressRouteGVK, fnName)
	require.False(t, ok)
}

func TestFunctionReconciler_withdrawsTheRouteOnHostnameConflict(t *testing.T) {
	// Arrange: a serving Function that then loses its hostname to an older one
	objs := servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA))
	h := newFnHarness(t, objs...)
	h.reachReady(fnVerA)
	require.NotNil(t, h.function().Status.Route)
	older := hostnameClaimant(t, "fn-0older", fnNamespace, h.function().CreationTimestamp.Time) // same timestamp: the name sorts first
	require.NoError(t, h.c.Create(context.Background(), older))

	// Act
	h.reconcile()

	// Assert
	require.Equal(t, reasonHostnameConflict, condition(h.function(), paasv1beta1.ConditionFunctionReady).Reason)
	require.Nil(t, h.function().Status.Route)
}

// A caller must not choose the principal the Function trusts. The blanking runs
// before ForwardAuth, whose authResponseHeaders then set the verified value; a
// blank in the last middleware would erase it.
func TestFunctionReconciler_blanksACallerSuppliedPrincipalBeforeAuthOnEveryRoute(t *testing.T) {
	for _, mode := range []paasv1beta1.FunctionAuth{paasv1beta1.FunctionAuthPublic, paasv1beta1.FunctionAuthIAM} {
		t.Run(string(mode), func(t *testing.T) {
			h := newFnHarness(t, servingFunction(mode, revisionService(fnVerA))...)
			h.cfg.WorkloadAuthAddress = fnAuthAddress

			h.reachReady(fnVerA)

			strip, ok := h.object(TraefikMiddlewareGVK, fnName+"-noprincipal")
			require.True(t, ok)
			require.Equal(t, map[string]any{"X-Minerva-Principal-Id": ""}, mustNested(t, strip, unstructured.NestedMap, "spec", "headers", "customRequestHeaders"))
			chain := h.function().Status.Route.Middlewares
			require.Equal(t, fnName+"-noprincipal", chain[0], "the blanking must precede ForwardAuth")
			headers, _ := h.object(TraefikMiddlewareGVK, fnName+"-headers")
			_, blanksPrincipal := mustNested(t, headers, unstructured.NestedMap, "spec", "headers", "customRequestHeaders")["X-Minerva-Principal-Id"]
			require.False(t, blanksPrincipal, "the last middleware must not erase the verified principal")
		})
	}
}
