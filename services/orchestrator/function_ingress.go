package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	// revisionServicePort is the port of the Revision's public Service, which
	// Knative's SKS creates; the activator or queue-proxy sits behind it.
	revisionServicePort = 80

	// revisionServiceRequeue is how long to wait for the Revision's Service to
	// appear before writing a route to it.
	revisionServiceRequeue = 5 * time.Second

	headerPrincipalID         = "X-Minerva-Principal-Id"
	headerKnativeNamespace    = "Knative-Serving-Namespace"
	headerKnativeRevision     = "Knative-Serving-Revision"
	headerAuthorization       = "Authorization"
	functionAuthSuffix        = "-auth"
	functionRateSuffix        = "-ratelimit"
	functionBodySuffix        = "-bodylimit"
	functionHeadersSuffix     = "-headers"
	functionNoPrincipalSuffix = "-noprincipal"
	functionInternalSuffix    = "-internal"

	// functionInternalEntryPoint is Traefik's cluster-only entryPoint; it is
	// never exposed outside the cluster.
	functionInternalEntryPoint = "fninternal"
	// functionInternalGateway is the Service in front of that entryPoint.
	functionInternalGateway = "traefik-fn-internal"
)

// TraefikMiddlewareGVK identifies Traefik's Middleware CRD (unstructured, like IngressRoute).
var TraefikMiddlewareGVK = schema.GroupVersionKind{Group: "traefik.io", Version: "v1alpha1", Kind: "Middleware"}

// functionHostname is the Function's full default hostname, or "" when it has
// no name-derived hostname label.
func functionHostname(fn *paasv1beta1.Function, appsBaseDomain string) string {
	label := fn.Labels[paasv1beta1.LabelHostname]
	if label == "" {
		return ""
	}
	return label + "." + appsBaseDomain
}

// FunctionHostnameIndex is the cache field index over a Function's hostname label (IMP-18).
const FunctionHostnameIndex = "paas.dev/function-hostname-label"

func functionHostnameIndexer(obj client.Object) []string {
	if label := obj.GetLabels()[paasv1beta1.LabelHostname]; label != "" {
		return []string{label}
	}
	return nil
}

// functionClaimants lists the Functions that carry the hostname label: an index lookup once
// SetupWithManager has registered the index, the label scan over every Function otherwise.
func (r *FunctionReconciler) functionClaimants(ctx context.Context, label string) (paasv1beta1.FunctionList, error) {
	var functions paasv1beta1.FunctionList
	var opt client.ListOption = client.MatchingLabels{paasv1beta1.LabelHostname: label}
	if r.HostnameIndexed {
		opt = client.MatchingFields{FunctionHostnameIndex: label}
	}
	err := r.List(ctx, &functions, opt)
	return functions, err
}

// applicationClaimants is the same lookup over Applications. The Application index is registered
// by ApplicationReconciler.SetupWithManager (cmd/orchestrator always sets it up before this one),
// so a Function reconciler never registers it a second time.
func (r *FunctionReconciler) applicationClaimants(ctx context.Context, label string) (paasv1beta1.ApplicationList, error) {
	var applications paasv1beta1.ApplicationList
	var opt client.ListOption = client.MatchingLabels{paasv1beta1.LabelHostname: label}
	if r.HostnameIndexed {
		opt = client.MatchingFields{ApplicationHostnameIndex: label}
	}
	err := r.List(ctx, &applications, opt)
	return applications, err
}

// losesHostname reports whether an older live Function or Application claims
// the same hostname, so the younger one yields instead of stealing its route
// (ADR-0080 1.). Name uniqueness is checked at create time; this is the last
// line of defence for a race between two creates.
func (r *FunctionReconciler) losesHostname(ctx context.Context, fn *paasv1beta1.Function) (bool, error) {
	label := fn.Labels[paasv1beta1.LabelHostname]
	if label == "" {
		return false, nil
	}
	functions, err := r.functionClaimants(ctx, label)
	if err != nil {
		return false, err
	}
	for i := range functions.Items {
		other := &functions.Items[i]
		if other.UID == fn.UID && other.Namespace == fn.Namespace && other.Name == fn.Name {
			continue
		}
		if other.DeletionTimestamp.IsZero() && claimedBefore(&other.ObjectMeta, &fn.ObjectMeta) {
			return true, nil
		}
	}
	applications, err := r.applicationClaimants(ctx, label)
	if err != nil {
		return false, err
	}
	for i := range applications.Items {
		other := &applications.Items[i]
		if other.DeletionTimestamp.IsZero() && claimedBefore(&other.ObjectMeta, &fn.ObjectMeta) {
			return true, nil
		}
	}
	return false, nil
}

// requiresAuth is true for IAM mode, which is also the default (ADR-0111).
func requiresAuth(fn *paasv1beta1.Function) bool {
	return fn.Spec.Invocation.Auth != paasv1beta1.FunctionAuthPublic
}

// Per-Function limits on the public route, applied before the auth hop so that
// rejected traffic never wakes a scaled-to-zero Function (ADR-0111). Traefik
// counts the rate per client IP.
const (
	functionRatePeriod          = time.Second
	functionRateAverage         = 100
	functionRateBurst           = 200
	functionMaxRequestBodyBytes = 10 << 20
)

// ensureRouting publishes the Revision currently serving, on the public
// hostname and on the in-cluster name (function-design.md ch.4). It returns how long
// to wait before trying again when the Revision's Service does not exist yet.
func (r *FunctionReconciler) ensureRouting(ctx context.Context, fn *paasv1beta1.Function) (time.Duration, error) {
	serving := fn.Status.CurrentVersionRef
	if serving == "" {
		return 0, r.setRoute(ctx, fn, nil)
	}
	revision := fn.Name + "-" + serving
	var svc corev1.Service
	if err := r.Get(ctx, types.NamespacedName{Namespace: fn.Namespace, Name: revision}, &svc); err != nil {
		if apierrors.IsNotFound(err) {
			return revisionServiceRequeue, nil
		}
		return 0, err
	}
	iam := requiresAuth(fn)
	if err := r.ensureMiddleware(ctx, buildFunctionNoPrincipal(fn)); err != nil {
		return 0, err
	}
	if err := r.ensureMiddleware(ctx, buildFunctionHeaders(fn, revision, iam)); err != nil {
		return 0, err
	}
	if err := r.ensureInternalRouting(ctx, fn, revision); err != nil {
		return 0, err
	}
	return 0, r.ensurePublicRouting(ctx, fn, revision, iam)
}

// ensureInternalRouting serves <function-id>.<namespace>.svc through the
// fninternal entryPoint for in-cluster callers. It adds no auth hop: the
// boundary is the Environment's NetworkPolicy (ADR-0081, ADR-0111).
func (r *FunctionReconciler) ensureInternalRouting(ctx context.Context, fn *paasv1beta1.Function, revision string) error {
	if err := r.ensureMiddleware(ctx, buildFunctionInternalRoute(fn, revision)); err != nil {
		return err
	}
	return r.ensureInternalGatewayService(ctx, buildFunctionInternalGateway(fn, r.Config.TraefikNamespace))
}

func (r *FunctionReconciler) ensureInternalGatewayService(ctx context.Context, desired *corev1.Service) error {
	return ensureObject(ctx, r.Client, desired, desiredHash(desired.Spec), func(existing, want client.Object) {
		e, w := existing.(*corev1.Service), want.(*corev1.Service)
		e.Spec.ExternalName = w.Spec.ExternalName
		e.Labels = mergeLabels(e.Labels, w.Labels)
	})
}

// ensurePublicRouting publishes the Function's hostname on the apps entryPoint.
func (r *FunctionReconciler) ensurePublicRouting(ctx context.Context, fn *paasv1beta1.Function, revision string, iam bool) error {
	host := functionHostname(fn, r.Config.AppsBaseDomain)
	if host == "" {
		return r.setRoute(ctx, fn, nil)
	}
	if iam && r.Config.WorkloadAuthAddress == "" {
		// Fail closed: never expose an IAM Function without its auth hop. Custom
		// domains read status.route, so withdrawing it closes them too (ADR-0112).
		if err := r.unpublish(ctx, fn); err != nil {
			return err
		}
		return r.setRoute(ctx, fn, nil)
	}
	for _, limit := range []*unstructured.Unstructured{buildFunctionRateLimit(fn), buildFunctionBodyLimit(fn)} {
		if err := r.ensureMiddleware(ctx, limit); err != nil {
			return err
		}
	}
	if iam {
		if err := r.ensureMiddleware(ctx, buildFunctionAuth(fn, r.Config.WorkloadAuthAddress)); err != nil {
			return err
		}
	} else if err := r.deleteIfExists(ctx, TraefikMiddlewareGVK, fn.Namespace, fn.Name+functionAuthSuffix); err != nil {
		return err
	}
	if err := r.ensureMiddleware(ctx, buildFunctionIngressRoute(fn, host, revision, iam)); err != nil {
		return err
	}
	// Only after the middlewares and the IngressRoute are in place, so a custom
	// domain never points at a backend or chain that does not exist yet.
	return r.setRoute(ctx, fn, functionWorkloadRoute(fn, revision, iam))
}

// setRoute publishes the route custom domains follow (ADR-0112); nil withdraws it.
func (r *FunctionReconciler) setRoute(ctx context.Context, fn *paasv1beta1.Function, route *paasv1beta1.WorkloadRoute) error {
	if equality.Semantic.DeepEqual(fn.Status.Route, route) {
		return nil
	}
	updated := fn.DeepCopy()
	updated.Status.Route = route
	if err := r.Status().Update(ctx, updated); err != nil {
		return err
	}
	fn.Status = updated.Status
	fn.ResourceVersion = updated.ResourceVersion
	return nil
}

// functionPublicMiddlewares is the ordered chain of the public route. The
// IngressRoute and status.route both derive from it, so a custom domain applies
// exactly the limits and auth the default hostname does. It starts with the
// principal blanking so a caller-supplied X-Minerva-Principal-Id never survives
// to the ForwardAuth hop that sets the verified one.
func functionPublicMiddlewares(fn *paasv1beta1.Function, iam bool) []string {
	chain := []string{fn.Name + functionNoPrincipalSuffix, fn.Name + functionRateSuffix, fn.Name + functionBodySuffix}
	if iam {
		chain = append(chain, fn.Name+functionAuthSuffix)
	}
	return append(chain, fn.Name+functionHeadersSuffix)
}

func functionWorkloadRoute(fn *paasv1beta1.Function, revision string, iam bool) *paasv1beta1.WorkloadRoute {
	return &paasv1beta1.WorkloadRoute{
		Kind: "Service", Name: revision, Port: revisionServicePort,
		Middlewares: functionPublicMiddlewares(fn, iam),
	}
}

// unpublish removes the Function's public route and its auth middleware. The
// headers middleware stays: the internal route uses it too.
func (r *FunctionReconciler) unpublish(ctx context.Context, fn *paasv1beta1.Function) error {
	for _, target := range []struct {
		gvk  schema.GroupVersionKind
		name string
	}{
		{TraefikIngressRouteGVK, fn.Name},
		{TraefikMiddlewareGVK, fn.Name + functionAuthSuffix},
		{TraefikMiddlewareGVK, fn.Name + functionRateSuffix},
		{TraefikMiddlewareGVK, fn.Name + functionBodySuffix},
	} {
		if err := r.deleteIfExists(ctx, target.gvk, fn.Namespace, target.name); err != nil {
			return err
		}
	}
	return nil
}

func (r *FunctionReconciler) deleteIfExists(ctx context.Context, gvk schema.GroupVersionKind, namespace, name string) error {
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(gvk)
	o.SetNamespace(namespace)
	o.SetName(name)
	if err := r.Delete(ctx, o); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

// ensureMiddleware creates or updates a Traefik object (Middleware or
// IngressRoute) whose whole spec is owned by the reconciler.
func (r *FunctionReconciler) ensureMiddleware(ctx context.Context, desired *unstructured.Unstructured) error {
	spec, _, _ := unstructured.NestedMap(desired.Object, "spec")
	return ensureObject(ctx, r.Client, desired, desiredHash(spec), func(existing, want client.Object) {
		e, w := existing.(*unstructured.Unstructured), want.(*unstructured.Unstructured)
		e.Object["spec"] = w.Object["spec"]
		e.SetLabels(mergeLabels(e.GetLabels(), w.GetLabels()))
	})
}

func newFunctionTraefikObject(fn *paasv1beta1.Function, gvk schema.GroupVersionKind, name string, spec map[string]any) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	o.SetGroupVersionKind(gvk)
	o.SetName(name)
	o.SetNamespace(fn.Namespace)
	o.SetLabels(functionLabels(fn))
	o.SetOwnerReferences(functionOwner(fn))
	return o
}

// buildFunctionHeaders names the Revision for the activator, which routes by
// these headers (spike S8/S9). In IAM mode it also blanks Authorization: the
// caller's Bearer token is for the platform, not for the Function (ADR-0111).
func buildFunctionHeaders(fn *paasv1beta1.Function, revision string, dropAuthorization bool) *unstructured.Unstructured {
	headers := map[string]any{
		headerKnativeNamespace: fn.Namespace,
		headerKnativeRevision:  revision,
	}
	if dropAuthorization {
		headers[headerAuthorization] = ""
	}
	return newFunctionTraefikObject(fn, TraefikMiddlewareGVK, fn.Name+functionHeadersSuffix, map[string]any{
		"headers": map[string]any{"customRequestHeaders": headers},
	})
}

// buildFunctionNoPrincipal blanks X-Minerva-Principal-Id so the Function only
// ever sees a value the platform set (ForwardAuth in IAM mode) and never one
// the caller chose. It is its own middleware, ahead of ForwardAuth, because
// Traefik applies customRequestHeaders in chain order: blanking in the last
// middleware would erase the verified value. The internal route uses it too.
func buildFunctionNoPrincipal(fn *paasv1beta1.Function) *unstructured.Unstructured {
	return newFunctionTraefikObject(fn, TraefikMiddlewareGVK, fn.Name+functionNoPrincipalSuffix, map[string]any{
		"headers": map[string]any{"customRequestHeaders": map[string]any{headerPrincipalID: ""}},
	})
}

// buildFunctionAuth is the ForwardAuth hop to workload-auth, which sets the
// caller's principal id on the request it lets through.
func buildFunctionAuth(fn *paasv1beta1.Function, address string) *unstructured.Unstructured {
	url := strings.TrimSuffix(address, "/") + "/function/projects/" + fn.Labels[paasv1beta1.LabelProjectID]
	return newFunctionTraefikObject(fn, TraefikMiddlewareGVK, fn.Name+functionAuthSuffix, map[string]any{
		"forwardAuth": workloadForwardAuth(url),
	})
}

func buildFunctionRateLimit(fn *paasv1beta1.Function) *unstructured.Unstructured {
	return newFunctionTraefikObject(fn, TraefikMiddlewareGVK, fn.Name+functionRateSuffix, map[string]any{
		"rateLimit": map[string]any{
			"average": int64(functionRateAverage),
			"burst":   int64(functionRateBurst),
			"period":  functionRatePeriod.String(),
		},
	})
}

func buildFunctionBodyLimit(fn *paasv1beta1.Function) *unstructured.Unstructured {
	return newFunctionTraefikObject(fn, TraefikMiddlewareGVK, fn.Name+functionBodySuffix, map[string]any{
		"buffering": map[string]any{"maxRequestBodyBytes": int64(functionMaxRequestBodyBytes)},
	})
}

func buildFunctionIngressRoute(fn *paasv1beta1.Function, host, revision string, iam bool) *unstructured.Unstructured {
	var middlewares []any
	for _, name := range functionPublicMiddlewares(fn, iam) {
		middlewares = append(middlewares, map[string]any{"name": name})
	}
	return newFunctionTraefikObject(fn, TraefikIngressRouteGVK, fn.Name, map[string]any{
		"entryPoints": []any{appsEntryPoint},
		"routes": []any{map[string]any{
			"kind":        "Rule",
			"match":       fmt.Sprintf("Host(`%s`)", host),
			"middlewares": middlewares,
			"services": []any{map[string]any{
				"name": revision, "kind": "Service", "port": int64(revisionServicePort),
			}},
		}},
		// Empty tls selects Traefik's default certificate: the wildcard for the apps domain.
		"tls": map[string]any{},
	})
}

// buildFunctionInternalRoute serves the in-cluster host. The headers middleware
// is shared with the public route; its blanked Authorization (IAM mode) is
// harmless here because in-cluster callers have no Bearer for the platform.
func buildFunctionInternalRoute(fn *paasv1beta1.Function, revision string) *unstructured.Unstructured {
	return newFunctionTraefikObject(fn, TraefikIngressRouteGVK, fn.Name+functionInternalSuffix, map[string]any{
		"entryPoints": []any{functionInternalEntryPoint},
		"routes": []any{map[string]any{
			"kind":  "Rule",
			"match": fmt.Sprintf("Host(`%s.%s.svc`)", fn.Name, fn.Namespace),
			"middlewares": []any{
				map[string]any{"name": fn.Name + functionNoPrincipalSuffix},
				map[string]any{"name": fn.Name + functionHeadersSuffix},
			},
			"services": []any{map[string]any{
				"name": revision, "kind": "Service", "port": int64(revisionServicePort),
			}},
		}},
	})
}

// buildFunctionInternalGateway is the <function-id> Service that makes
// http://<function-id>.<namespace>.svc resolve to Traefik's fninternal entryPoint.
func buildFunctionInternalGateway(fn *paasv1beta1.Function, traefikNamespace string) *corev1.Service {
	return &corev1.Service{
		Name:            fn.Name,
		Namespace:       fn.Namespace,
		Labels:          functionLabels(fn),
		OwnerReferences: functionOwner(fn),
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeExternalName,
			// Fully qualified: CoreDNS follows the CNAME as an absolute name, so a
			// "<svc>.<ns>.svc" target that only resolves through a client's search
			// path fails (found on the kind dev cluster).
			ExternalName: fmt.Sprintf("%s.%s.svc.cluster.local", functionInternalGateway, traefikNamespace),
		},
	}
}
