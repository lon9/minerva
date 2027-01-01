package routing

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	drNamespace = "env-1"
	drName      = "cd-1"
	drApp       = "app-aaaaaaaaaa"
	drHostname  = "www.example.com"
)

type drHarness struct {
	t *testing.T
	c client.Client
}

func newDRHarness(t *testing.T, objs ...client.Object) *drHarness {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	for _, gvk := range []schema.GroupVersionKind{traefikIngressRouteGVK, certManagerCertificateGVK} {
		scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		gvk.Kind += "List"
		scheme.AddKnownTypeWithName(gvk, &unstructured.UnstructuredList{})
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.CustomDomain{}, &paasv1beta1.Application{}, &paasv1beta1.Function{}).Build()
	return &drHarness{t: t, c: c}
}

func (h *drHarness) reconcile() reconcile.Result {
	h.t.Helper()
	r := &CustomDomainReconciler{Client: h.c, IssuerName: "custom-domains-acme-http01"}
	res, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: drNamespace, Name: drName})
	require.NoError(h.t, err)
	return res
}

func (h *drHarness) get(obj client.Object, name string) {
	h.t.Helper()
	require.NoError(h.t, h.c.Get(context.Background(), types.NamespacedName{Namespace: drNamespace, Name: name}, obj))
}

func (h *drHarness) exists(obj client.Object, name string) bool {
	h.t.Helper()
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: drNamespace, Name: name}, obj)
	if apierrors.IsNotFound(err) {
		return false
	}
	require.NoError(h.t, err)
	return true
}

func (h *drHarness) domain() *paasv1beta1.CustomDomain {
	h.t.Helper()
	var d paasv1beta1.CustomDomain
	h.get(&d, drName)
	return &d
}

// issue plays cert-manager: the Certificate becomes Ready with the given expiry.
func (h *drHarness) issue(notBefore, notAfter time.Time) {
	h.t.Helper()
	cert := newCertificate()
	h.get(cert, drName)
	require.NoError(h.t, unstructured.SetNestedSlice(cert.Object, []any{map[string]any{"type": "Ready", "status": "True"}}, "status", "conditions"))
	require.NoError(h.t, unstructured.SetNestedField(cert.Object, notBefore.UTC().Format(time.RFC3339), "status", "notBefore"))
	require.NoError(h.t, unstructured.SetNestedField(cert.Object, notAfter.UTC().Format(time.RFC3339), "status", "notAfter"))
	require.NoError(h.t, h.c.Update(context.Background(), cert))
}

func drDomain(mutate func(*paasv1beta1.CustomDomain)) *paasv1beta1.CustomDomain {
	d := &paasv1beta1.CustomDomain{
		Namespace: drNamespace, Name: drName, UID: "uid-cd", Generation: 1,
		Spec: paasv1beta1.CustomDomainSpec{ProjectID: "p1", Hostname: drHostname, TargetRef: paasv1beta1.CustomDomainTargetRef{Kind: "Application", Name: drApp}},
	}
	if mutate != nil {
		mutate(d)
	}
	return d
}

func drApplication(route *paasv1beta1.WorkloadRoute) *paasv1beta1.Application {
	return &paasv1beta1.Application{
		Namespace: drNamespace, Name: drApp,
		Status: paasv1beta1.ApplicationStatus{Route: route},
	}
}

var serviceRoute = &paasv1beta1.WorkloadRoute{Kind: "Service", Name: drApp, Port: 8080}

const drFunction = "fn-aaaaaaaaaa"

func drFunctionDomain() *paasv1beta1.CustomDomain {
	return drDomain(func(d *paasv1beta1.CustomDomain) {
		d.Spec.TargetRef = paasv1beta1.CustomDomainTargetRef{Kind: "Function", Name: drFunction}
	})
}

func drFunctionObject(route *paasv1beta1.WorkloadRoute) *paasv1beta1.Function {
	return &paasv1beta1.Function{
		Namespace: drNamespace, Name: drFunction,
		Status: paasv1beta1.FunctionStatus{Route: route},
	}
}

var functionRoute = &paasv1beta1.WorkloadRoute{
	Kind: "Service", Name: drFunction + "-v1", Port: 80,
	Middlewares: []string{drFunction + "-ratelimit", drFunction + "-bodylimit", drFunction + "-auth", drFunction + "-headers"},
}

func (h *drHarness) serveFunction() {
	h.t.Helper()
	h.reconcile()
	h.issue(time.Now(), time.Now().Add(time.Hour))
	h.reconcile()
}

func TestCustomDomainReconciler_routesAFunctionThroughItsMiddlewaresInOrder(t *testing.T) {
	// Arrange
	h := newDRHarness(t, drFunctionDomain(), drFunctionObject(functionRoute))

	// Act
	h.serveFunction()

	// Assert
	route := newIngressRoute()
	h.get(route, drName)
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "routes")
	rule := rules[0].(map[string]any)
	require.Equal(t, []any{
		map[string]any{"name": drFunction + "-ratelimit"},
		map[string]any{"name": drFunction + "-bodylimit"},
		map[string]any{"name": drFunction + "-auth"},
		map[string]any{"name": drFunction + "-headers"},
	}, rule["middlewares"])
	require.Equal(t, []any{map[string]any{"name": drFunction + "-v1", "kind": "Service", "port": int64(80)}}, rule["services"])
	refs := route.GetOwnerReferences()
	require.Equal(t, "CustomDomain", refs[0].Kind)
}

func TestCustomDomainReconciler_omitsMiddlewaresForAnApplication(t *testing.T) {
	h := newDRHarness(t, drDomain(nil), drApplication(serviceRoute))
	h.serveFunction()

	route := newIngressRoute()
	h.get(route, drName)
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "routes")
	_, has := rules[0].(map[string]any)["middlewares"]
	require.False(t, has)
}

func TestCustomDomainReconciler_withdrawsTheIngressRouteWhenTheFunctionUnpublishes(t *testing.T) {
	// Arrange: serving, then the Orchestrator fails closed and clears status.route
	h := newDRHarness(t, drFunctionDomain(), drFunctionObject(functionRoute))
	h.serveFunction()
	require.True(t, h.exists(newIngressRoute(), drName))
	var fn paasv1beta1.Function
	h.get(&fn, drFunction)
	fn.Status.Route = nil
	require.NoError(t, h.c.Status().Update(context.Background(), &fn))

	// Act
	res := h.reconcile()

	// Assert: no route that bypasses the auth hop; the certificate stays
	require.NotZero(t, res.RequeueAfter)
	require.False(t, h.exists(newIngressRoute(), drName))
	require.True(t, h.exists(newCertificate(), drName))
	c := condition(h.domain(), paasv1beta1.ConditionRouteReady)
	require.Equal(t, metav1.ConditionFalse, c.Status)
	require.Equal(t, reasonTargetNotReady, c.Reason)
}

func TestCustomDomainReconciler_followsAFunctionMiddlewareChange(t *testing.T) {
	h := newDRHarness(t, drFunctionDomain(), drFunctionObject(functionRoute))
	h.serveFunction()
	var fn paasv1beta1.Function
	h.get(&fn, drFunction)
	fn.Status.Route = &paasv1beta1.WorkloadRoute{Kind: "Service", Name: drFunction + "-v2", Port: 80, Middlewares: []string{drFunction + "-headers"}}
	require.NoError(t, h.c.Status().Update(context.Background(), &fn))

	h.reconcile()

	route := newIngressRoute()
	h.get(route, drName)
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "routes")
	rule := rules[0].(map[string]any)
	require.Equal(t, []any{map[string]any{"name": drFunction + "-headers"}}, rule["middlewares"])
	require.Equal(t, []any{map[string]any{"name": drFunction + "-v2", "kind": "Service", "port": int64(80)}}, rule["services"])
}

func TestCustomDomainReconciler_mapsFunctionChangesToTheirDomains(t *testing.T) {
	h := newDRHarness(t, drFunctionDomain(), drDomain(func(d *paasv1beta1.CustomDomain) { d.Name = "other" }), drFunctionObject(nil))
	r := &CustomDomainReconciler{Client: h.c}

	reqs := r.targetToDomains("Function")(context.Background(), drFunctionObject(nil))

	require.Equal(t, []reconcile.Request{{Namespace: drNamespace, Name: drName}}, reqs)
}

func condition(d *paasv1beta1.CustomDomain, t string) *metav1.Condition {
	return apimeta.FindStatusCondition(d.Status.Conditions, t)
}

func TestCustomDomainReconciler_ignoresMissingDomains(t *testing.T) {
	h := newDRHarness(t)
	require.NotPanics(t, func() { h.reconcile() })
}

func TestCustomDomainReconciler_ownsItsChildrenSoTheGarbageCollectorCleansThemUp(t *testing.T) {
	// Arrange
	h := newDRHarness(t, drDomain(nil), drApplication(serviceRoute))
	h.reconcile()
	h.issue(time.Now(), time.Now().Add(time.Hour))

	// Act
	h.reconcile()

	// Assert
	require.Empty(t, h.domain().Finalizers, "nothing holds the CustomDomain: the owner references do the cleanup")
	for _, o := range []*unstructured.Unstructured{newCertificate(), newIngressRoute()} {
		require.NoError(t, h.c.Get(context.Background(), types.NamespacedName{Namespace: drNamespace, Name: drName}, o))
		refs := o.GetOwnerReferences()
		require.Len(t, refs, 1)
		require.Equal(t, "CustomDomain", refs[0].Kind)
		require.True(t, *refs[0].Controller)
		require.True(t, *refs[0].BlockOwnerDeletion, "foreground deletion waits for this child")
	}
}

func TestCustomDomainReconciler_waitsAndRequeuesWhileTheApplicationIsMissing(t *testing.T) {
	h := newDRHarness(t, drDomain(nil))

	res := h.reconcile()

	require.NotZero(t, res.RequeueAfter)
	c := condition(h.domain(), paasv1beta1.ConditionRouteReady)
	require.NotNil(t, c)
	require.Equal(t, metav1.ConditionFalse, c.Status)
	require.Equal(t, reasonTargetNotReady, c.Reason)
	require.False(t, h.exists(newCertificate(), drName))
}

func TestCustomDomainReconciler_waitsWhileTheApplicationHasNoRoute(t *testing.T) {
	h := newDRHarness(t, drDomain(nil), drApplication(nil))

	res := h.reconcile()

	require.NotZero(t, res.RequeueAfter)
	require.Equal(t, reasonTargetNotReady, condition(h.domain(), paasv1beta1.ConditionRouteReady).Reason)
	require.False(t, h.exists(newCertificate(), drName))
}

func TestCustomDomainReconciler_requestsAHTTP01CertificateAndWithholdsTheRouteUntilItIsReady(t *testing.T) {
	// Arrange
	h := newDRHarness(t, drDomain(nil), drApplication(serviceRoute))

	// Act
	h.reconcile()

	// Assert: the Certificate asks the dedicated issuer for exactly the hostname
	cert := newCertificate()
	h.get(cert, drName)
	dnsNames, _, _ := unstructured.NestedStringSlice(cert.Object, "spec", "dnsNames")
	require.Equal(t, []string{drHostname}, dnsNames)
	secret, _, _ := unstructured.NestedString(cert.Object, "spec", "secretName")
	require.Equal(t, "cd-1-tls", secret)
	issuer, _, _ := unstructured.NestedStringMap(cert.Object, "spec", "issuerRef")
	require.Equal(t, map[string]string{"name": "custom-domains-acme-http01", "kind": "ClusterIssuer", "group": "cert-manager.io"}, issuer)
	rotation, _, _ := unstructured.NestedString(cert.Object, "spec", "privateKey", "rotationPolicy")
	require.Equal(t, "Always", rotation)
	require.Equal(t, drName, cert.GetOwnerReferences()[0].Name)
	// Assert: no route yet, otherwise the wildcard certificate would be served for this SNI
	require.False(t, h.exists(newIngressRoute(), drName))
	d := h.domain()
	require.Equal(t, metav1.ConditionFalse, condition(d, paasv1beta1.ConditionCertificateReady).Status)
	require.Equal(t, metav1.ConditionFalse, condition(d, paasv1beta1.ConditionRouteReady).Status)
	require.Equal(t, reasonCertificateNotReady, condition(d, paasv1beta1.ConditionRouteReady).Reason)
}

func TestCustomDomainReconciler_createsTheIngressRouteOnceTheCertificateIsReady(t *testing.T) {
	// Arrange
	h := newDRHarness(t, drDomain(nil), drApplication(serviceRoute))
	h.reconcile()
	notBefore := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	notAfter := notBefore.Add(90 * 24 * time.Hour)
	h.issue(notBefore, notAfter)

	// Act
	h.reconcile()

	// Assert
	route := newIngressRoute()
	h.get(route, drName)
	entryPoints, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "entryPoints")
	require.Equal(t, []string{"apps"}, entryPoints)
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "routes")
	require.Len(t, rules, 1)
	rule := rules[0].(map[string]any)
	require.Equal(t, "Host(`www.example.com`)", rule["match"])
	require.Equal(t, []any{map[string]any{"name": drApp, "kind": "Service", "port": int64(8080)}}, rule["services"])
	tlsSecret, _, _ := unstructured.NestedString(route.Object, "spec", "tls", "secretName")
	require.Equal(t, "cd-1-tls", tlsSecret)
	require.Equal(t, drName, route.GetOwnerReferences()[0].Name)

	d := h.domain()
	require.Equal(t, metav1.ConditionTrue, condition(d, paasv1beta1.ConditionCertificateReady).Status)
	require.Equal(t, metav1.ConditionTrue, condition(d, paasv1beta1.ConditionRouteReady).Status)
	require.NotNil(t, d.Status.Certificate)
	require.True(t, notAfter.Equal(d.Status.Certificate.NotAfter.Time))
	require.True(t, notBefore.Equal(d.Status.Certificate.IssuedAt.Time))
	require.Equal(t, d.Generation, d.Status.ObservedGeneration)
}

func TestCustomDomainReconciler_routesToTheTraefikServiceDuringACanary(t *testing.T) {
	h := newDRHarness(t, drDomain(nil), drApplication(&paasv1beta1.WorkloadRoute{Kind: "TraefikService", Name: drApp, Port: 8080}))
	h.reconcile()
	h.issue(time.Now(), time.Now().Add(time.Hour))

	h.reconcile()

	route := newIngressRoute()
	h.get(route, drName)
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "routes")
	require.Equal(t, []any{map[string]any{"name": drApp, "kind": "TraefikService"}}, rules[0].(map[string]any)["services"])
}

func TestCustomDomainReconciler_followsAChangeOfTheWorkloadRoute(t *testing.T) {
	// Arrange
	h := newDRHarness(t, drDomain(nil), drApplication(serviceRoute))
	h.reconcile()
	h.issue(time.Now(), time.Now().Add(time.Hour))
	h.reconcile()
	var app paasv1beta1.Application
	h.get(&app, drApp)
	app.Status.Route = &paasv1beta1.WorkloadRoute{Kind: "Service", Name: drApp, Port: 9090}
	require.NoError(t, h.c.Status().Update(context.Background(), &app))

	// Act
	h.reconcile()

	// Assert
	route := newIngressRoute()
	h.get(route, drName)
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "routes")
	require.Equal(t, []any{map[string]any{"name": drApp, "kind": "Service", "port": int64(9090)}}, rules[0].(map[string]any)["services"])
}

func TestCustomDomainReconciler_keepsTheRouteWhileTheCertificateIsBeingRenewed(t *testing.T) {
	// Arrange: already serving
	h := newDRHarness(t, drDomain(nil), drApplication(serviceRoute))
	h.reconcile()
	h.issue(time.Now(), time.Now().Add(time.Hour))
	h.reconcile()
	cert := newCertificate()
	h.get(cert, drName)
	require.NoError(t, unstructured.SetNestedSlice(cert.Object, []any{map[string]any{"type": "Ready", "status": "False", "reason": "Issuing"}}, "status", "conditions"))
	require.NoError(t, h.c.Update(context.Background(), cert))

	// Act
	h.reconcile()

	// Assert: the old Secret still serves, so the route is not torn down
	require.True(t, h.exists(newIngressRoute(), drName))
	d := h.domain()
	require.Equal(t, metav1.ConditionFalse, condition(d, paasv1beta1.ConditionCertificateReady).Status)
	require.Equal(t, metav1.ConditionTrue, condition(d, paasv1beta1.ConditionRouteReady).Status)
}

func TestCustomDomainReconciler_doesNothingForADomainBeingDeleted(t *testing.T) {
	// Arrange: a foreground-deleting domain still carries the API server's own finalizer
	h := newDRHarness(t, drDomain(func(d *paasv1beta1.CustomDomain) {
		d.Finalizers = []string{metav1.FinalizerDeleteDependents}
	}), drApplication(serviceRoute))
	require.NoError(t, h.c.Delete(context.Background(), h.domain()))

	// Act
	h.reconcile()

	// Assert: it neither recreates children nor touches the object
	require.False(t, h.exists(newCertificate(), drName))
	require.False(t, h.exists(newIngressRoute(), drName))
}
