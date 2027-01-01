package routing

import (
	"context"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/reconcileconc"
)

// The Traefik and cert-manager CRDs are handled unstructured, like the
// Orchestrator does for Traefik and Flagger: their Go types would pull in two
// large dependencies for a handful of fields.
var (
	traefikIngressRouteGVK    = schema.GroupVersionKind{Group: "traefik.io", Version: "v1alpha1", Kind: "IngressRoute"}
	certManagerCertificateGVK = schema.GroupVersionKind{Group: "cert-manager.io", Version: "v1", Kind: "Certificate"}
)

const (
	// DefaultIssuerName is the dedicated HTTP-01 ClusterIssuer (ADR-0105); it is
	// separate from the wildcard issuer of the default hostnames.
	DefaultIssuerName = "custom-domains-acme-http01"

	// appsEntryPoint is the tenant entryPoint, shared with the default
	// hostnames so the common rate limit and body limit apply (ADR-0105).
	appsEntryPoint = "apps"

	reasonTargetNotReady      = "TargetNotReady"
	reasonCertificateNotReady = "CertificateNotReady"
	reasonRouteReady          = "RouteReady"

	// targetWaitInterval is how often a CustomDomain re-checks a target that has
	// no route yet. Target changes also wake it up through a watch; this only
	// bounds the wait if an event is missed.
	targetWaitInterval = 30 * time.Second
	// certificateWaitInterval is the safety re-check while cert-manager issues.
	certificateWaitInterval = time.Minute
)

// CustomDomainReconciler realizes a CustomDomain: a cert-manager Certificate
// and, once it is issued, a Traefik IngressRoute pointing at the Application's
// published backend (ADR-0103, ADR-0105).
type CustomDomainReconciler struct {
	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	MaxConcurrentReconciles int
	client.Client
	// IssuerName is the ClusterIssuer to request certificates from; empty means DefaultIssuerName.
	IssuerName string
}

func (r *CustomDomainReconciler) issuerName() string {
	if r.IssuerName != "" {
		return r.IssuerName
	}
	return DefaultIssuerName
}

func newCertificate() *unstructured.Unstructured {
	c := &unstructured.Unstructured{}
	c.SetGroupVersionKind(certManagerCertificateGVK)
	return c
}

func newIngressRoute() *unstructured.Unstructured {
	c := &unstructured.Unstructured{}
	c.SetGroupVersionKind(traefikIngressRouteGVK)
	return c
}

// tlsSecretName is where cert-manager stores the domain's key pair. It lives in
// the tenant's Environment Namespace because an IngressRoute can only reference
// a Secret of its own Namespace.
func tlsSecretName(d *paasv1beta1.CustomDomain) string { return d.Name + "-tls" }

// Reconcile drives one CustomDomain.
func (r *CustomDomainReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var d paasv1beta1.CustomDomain
	if err := r.Get(ctx, req.NamespacedName, &d); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	// Deletion needs no work here: the Certificate and IngressRoute are owned by
	// the CustomDomain, and cert-manager makes the TLS Secret an owned child of
	// the Certificate (--enable-certificate-owner-ref), so the garbage collector
	// removes all three. routing-admin deletes with foreground propagation, which
	// keeps the CustomDomain (and the hostname claim) until the children are gone.
	if !d.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	route, err := r.targetRoute(ctx, &d)
	if err != nil {
		return ctrl.Result{}, err
	}
	if route == nil {
		// A target that stops publishing (a Function failing closed, ADR-0112)
		// must not keep a route that bypasses its middlewares. The certificate
		// stays so the domain recovers without reissuing.
		if err := r.deleteIngressRoute(ctx, &d); err != nil {
			return ctrl.Result{}, err
		}
		err := r.setStatus(ctx, &d, statusUpdate{
			route: newCondition(metav1.ConditionFalse, reasonTargetNotReady, "the target does not exist or has not published a route"),
		})
		return ctrl.Result{RequeueAfter: targetWaitInterval}, err
	}

	if err := r.ensureCertificate(ctx, &d); err != nil {
		return ctrl.Result{}, err
	}
	cert := newCertificate()
	if err := r.Get(ctx, types.NamespacedName{Namespace: d.Namespace, Name: d.Name}, cert); err != nil {
		return ctrl.Result{}, err
	}
	ready, reason, message := certificateReady(cert)
	update := statusUpdate{
		certificate: newCondition(boolStatus(ready), reason, message),
		issued:      certificateTimes(cert),
	}
	if ready {
		if err := r.ensureIngressRoute(ctx, &d, route); err != nil {
			return ctrl.Result{}, err
		}
		update.route = newCondition(metav1.ConditionTrue, reasonRouteReady, "the IngressRoute points at the target")
		return ctrl.Result{}, r.setStatus(ctx, &d, update)
	}
	// While a renewal is in progress the previous Secret still serves, so an
	// existing route is left alone; only a missing one is withheld.
	exists, err := r.routeExists(ctx, &d)
	if err != nil {
		return ctrl.Result{}, err
	}
	if exists {
		update.route = newCondition(metav1.ConditionTrue, reasonRouteReady, "the IngressRoute points at the target")
	} else {
		update.route = newCondition(metav1.ConditionFalse, reasonCertificateNotReady, "waiting for the certificate to be issued")
	}
	return ctrl.Result{RequeueAfter: certificateWaitInterval}, r.setStatus(ctx, &d, update)
}

// targetRoute is the backend published by the Orchestrator, or nil when the
// target is missing or has none (yet, or any more).
func (r *CustomDomainReconciler) targetRoute(ctx context.Context, d *paasv1beta1.CustomDomain) (*paasv1beta1.WorkloadRoute, error) {
	key := types.NamespacedName{Namespace: d.Namespace, Name: d.Spec.TargetRef.Name}
	var (
		obj   client.Object
		route func() *paasv1beta1.WorkloadRoute
	)
	switch d.Spec.TargetRef.Kind {
	case paasv1beta1.CustomDomainTargetApplication:
		app := &paasv1beta1.Application{}
		obj, route = app, func() *paasv1beta1.WorkloadRoute { return app.Status.Route }
	case paasv1beta1.CustomDomainTargetFunction:
		fn := &paasv1beta1.Function{}
		obj, route = fn, func() *paasv1beta1.WorkloadRoute { return fn.Status.Route }
	default:
		return nil, fmt.Errorf("unsupported targetRef kind %q", d.Spec.TargetRef.Kind)
	}
	if err := r.Get(ctx, key, obj); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	return route(), nil
}

func (r *CustomDomainReconciler) deleteIngressRoute(ctx context.Context, d *paasv1beta1.CustomDomain) error {
	o := newIngressRoute()
	o.SetNamespace(d.Namespace)
	o.SetName(d.Name)
	return client.IgnoreNotFound(r.Delete(ctx, o))
}

func (r *CustomDomainReconciler) ensureCertificate(ctx context.Context, d *paasv1beta1.CustomDomain) error {
	desired := newCertificate()
	desired.SetName(d.Name)
	desired.SetNamespace(d.Namespace)
	desired.SetLabels(map[string]string{paasv1beta1.LabelProjectID: d.Spec.ProjectID})
	spec := map[string]any{
		"secretName": tlsSecretName(d),
		"dnsNames":   []any{d.Spec.Hostname},
		"issuerRef":  map[string]any{"name": r.issuerName(), "kind": "ClusterIssuer", "group": "cert-manager.io"},
		"privateKey": map[string]any{"rotationPolicy": "Always"},
	}
	desired.Object["spec"] = spec
	return r.apply(ctx, d, desired)
}

func (r *CustomDomainReconciler) ensureIngressRoute(ctx context.Context, d *paasv1beta1.CustomDomain, route *paasv1beta1.WorkloadRoute) error {
	backend := map[string]any{"name": route.Name, "kind": route.Kind}
	if route.Kind == "Service" {
		backend["port"] = int64(route.Port)
	}
	rule := map[string]any{
		"kind":     "Rule",
		"match":    fmt.Sprintf("Host(`%s`)", d.Spec.Hostname),
		"services": []any{backend},
	}
	if len(route.Middlewares) > 0 {
		middlewares := make([]any, len(route.Middlewares))
		for i, name := range route.Middlewares {
			middlewares[i] = map[string]any{"name": name}
		}
		rule["middlewares"] = middlewares
	}
	desired := newIngressRoute()
	desired.SetName(d.Name)
	desired.SetNamespace(d.Namespace)
	desired.SetLabels(map[string]string{paasv1beta1.LabelProjectID: d.Spec.ProjectID})
	desired.Object["spec"] = map[string]any{
		"entryPoints": []any{appsEntryPoint},
		"routes":      []any{rule},
		"tls":         map[string]any{"secretName": tlsSecretName(d)},
	}
	return r.apply(ctx, d, desired)
}

// apply creates desired, or overwrites the spec of the existing object when it
// differs. cert-manager and Traefik own only status/metadata, so the spec is
// ours to set; the owner reference makes the CustomDomain the garbage-collection
// root should the finalizer path be bypassed.
func (r *CustomDomainReconciler) apply(ctx context.Context, owner *paasv1beta1.CustomDomain, desired *unstructured.Unstructured) error {
	if err := controllerutil.SetControllerReference(owner, desired, r.Scheme()); err != nil {
		return err
	}
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(desired.GroupVersionKind())
	err := r.Get(ctx, client.ObjectKeyFromObject(desired), existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	want, _ := desired.Object["spec"].(map[string]any)
	if equalSpec(existing.Object["spec"], want) {
		return nil
	}
	existing.Object["spec"] = want
	return r.Update(ctx, existing)
}

func equalSpec(have any, want map[string]any) bool {
	h, ok := have.(map[string]any)
	if !ok {
		return false
	}
	// Defaulting by the webhooks adds fields to the stored spec; the desired
	// fields must all match, extras are tolerated.
	return containsAll(h, want)
}

func containsAll(have, want map[string]any) bool {
	for k, w := range want {
		hv, ok := have[k]
		if !ok || !containsValue(hv, w) {
			return false
		}
	}
	return true
}

// containsValue reports whether have carries want: maps may have extra keys and
// lists must match item for item, each item judged the same way, so a webhook
// defaulting a field inside a list item does not count as drift.
func containsValue(have, want any) bool {
	switch w := want.(type) {
	case map[string]any:
		h, ok := have.(map[string]any)
		return ok && containsAll(h, w)
	case []any:
		h, ok := have.([]any)
		if !ok || len(h) != len(w) {
			return false
		}
		for i := range w {
			if !containsValue(h[i], w[i]) {
				return false
			}
		}
		return true
	}
	return equality.Semantic.DeepEqual(have, want)
}

func (r *CustomDomainReconciler) routeExists(ctx context.Context, d *paasv1beta1.CustomDomain) (bool, error) {
	err := r.Get(ctx, types.NamespacedName{Namespace: d.Namespace, Name: d.Name}, newIngressRoute())
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// cleanup removes everything realized for the domain and releases the finalizer.
type statusUpdate struct {
	route       *metav1.Condition
	certificate *metav1.Condition
	issued      *paasv1beta1.CustomDomainCertificate
}

func newCondition(status metav1.ConditionStatus, reason, message string) *metav1.Condition {
	return &metav1.Condition{Status: status, Reason: reason, Message: message}
}

func boolStatus(b bool) metav1.ConditionStatus {
	if b {
		return metav1.ConditionTrue
	}
	return metav1.ConditionFalse
}

func (r *CustomDomainReconciler) setStatus(ctx context.Context, d *paasv1beta1.CustomDomain, u statusUpdate) error {
	updated := d.DeepCopy()
	updated.Status.ObservedGeneration = d.Generation
	if u.route != nil {
		c := *u.route
		c.Type, c.ObservedGeneration = paasv1beta1.ConditionRouteReady, d.Generation
		apimeta.SetStatusCondition(&updated.Status.Conditions, c)
	}
	if u.certificate != nil {
		c := *u.certificate
		c.Type, c.ObservedGeneration = paasv1beta1.ConditionCertificateReady, d.Generation
		apimeta.SetStatusCondition(&updated.Status.Conditions, c)
	}
	if u.issued != nil {
		updated.Status.Certificate = u.issued
	}
	if equality.Semantic.DeepEqual(d.Status, updated.Status) {
		return nil
	}
	return r.Status().Update(ctx, updated)
}

// SetupWithManager registers the reconciler for CustomDomains, waking it for
// the objects it owns and for changes to the Application or Function it points at.
func (r *CustomDomainReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&paasv1beta1.CustomDomain{}).
		Owns(newCertificate()).
		Owns(newIngressRoute()).
		Watches(&paasv1beta1.Application{}, handler.EnqueueRequestsFromMapFunc(r.targetToDomains(paasv1beta1.CustomDomainTargetApplication))).
		Watches(&paasv1beta1.Function{}, handler.EnqueueRequestsFromMapFunc(r.targetToDomains(paasv1beta1.CustomDomainTargetFunction))).
		WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}

func (r *CustomDomainReconciler) targetToDomains(kind string) handler.MapFunc {
	return func(ctx context.Context, obj client.Object) []reconcile.Request {
		var list paasv1beta1.CustomDomainList
		if err := r.List(ctx, &list, client.InNamespace(obj.GetNamespace())); err != nil {
			return nil
		}
		var reqs []reconcile.Request
		for i := range list.Items {
			ref := list.Items[i].Spec.TargetRef
			if ref.Kind == kind && ref.Name == obj.GetName() {
				reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
			}
		}
		return reqs
	}
}
