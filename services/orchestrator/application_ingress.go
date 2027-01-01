package orchestrator

import (
	"context"
	"fmt"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// TraefikIngressRouteGVK identifies Traefik's IngressRoute CRD. It is handled
// unstructured for the same reason as Flagger's Canary.
var TraefikIngressRouteGVK = schema.GroupVersionKind{Group: "traefik.io", Version: "v1alpha1", Kind: "IngressRoute"}

// appsEntryPoint is the tenant-only Traefik entryPoint (ADR-0080 3.).
const appsEntryPoint = "apps"

const (
	applicationAuthSuffix        = "-auth"
	applicationHeadersSuffix     = "-headers"
	applicationNoPrincipalSuffix = "-noprincipal"
	applicationNoTokenSuffix     = "-notoken"
	// workloadauthProxyHeader mirrors workloadauth.HeaderProxyAuthorization.
	workloadauthProxyHeader = "X-Minerva-Authorization"

	// reasonAuthUnavailable: the Application is in IAM mode but the Orchestrator
	// has no workload-auth address, so its public route is withheld (ADR-0122 4.).
	reasonAuthUnavailable = "AuthUnavailable"
)

// requiresApplicationAuth is true for IAM mode, which is also the default
// (ADR-0122).
func requiresApplicationAuth(app *paasv1beta1.Application) bool {
	return app.Spec.Access == nil || app.Spec.Access.Auth != paasv1beta1.ApplicationAuthPublic
}

// applicationPublicMiddlewares is the ordered chain after the apps entryPoint's
// own limits. The IngressRoute and status.route both derive from it, so a
// custom domain applies exactly the auth the default hostname does (ADR-0122 3.).
// It always starts with the principal blanking, so a caller-supplied
// X-Minerva-Principal-Id never reaches the Application: in PUBLIC mode nothing
// else would clear it, and in IAM mode it must be cleared before the ForwardAuth
// hop sets the verified value (IMP-12, CF-02).
func applicationPublicMiddlewares(app *paasv1beta1.Application, iam bool) []string {
	chain := []string{app.Name + applicationNoPrincipalSuffix}
	if iam {
		chain = append(chain, app.Name+applicationAuthSuffix, app.Name+applicationHeadersSuffix)
	}
	// Last, after ForwardAuth has read it, and the same in both modes, so no mode switch can
	// deliver the proxy's token to the Application (ADR-0163).
	return append(chain, app.Name+applicationNoTokenSuffix)
}

// ensurePublicRoute publishes the Application's public route with the auth its
// mode calls for. It returns false when the route had to be withheld because an
// IAM Application has no workload-auth to forward to: never a silent PUBLIC
// (ADR-0122 4.).
func (r *ApplicationReconciler) ensurePublicRoute(ctx context.Context, app *paasv1beta1.Application, canaryMode bool, port int32) (bool, error) {
	iam := requiresApplicationAuth(app)
	if iam && r.Config.WorkloadAuthAddress == "" {
		return false, r.withdrawPublicRoute(ctx, app)
	}
	// Middlewares first when turning auth on, last when turning it off, so the
	// IngressRoute never names a middleware that does not exist.
	middlewares := []*unstructured.Unstructured{buildApplicationNoPrincipal(app), buildApplicationNoToken(app)}
	if iam {
		middlewares = append(middlewares, buildApplicationAuth(app, r.Config.WorkloadAuthAddress), buildApplicationHeaders(app))
	}
	// Without a hostname there is no IngressRoute, so nothing would use them.
	if r.hostnameOf(app) != "" {
		for _, m := range middlewares {
			if err := r.ensureTraefikObject(ctx, m); err != nil {
				return false, err
			}
		}
	}
	if err := r.ensureIngressRoute(ctx, app, canaryMode, port, iam); err != nil {
		return false, err
	}
	if !iam {
		return true, r.deleteAuthMiddlewares(ctx, app)
	}
	return true, nil
}

// hasAuthHop reports whether a published route's chain includes the ForwardAuth hop.
func hasAuthHop(app *paasv1beta1.Application, route *paasv1beta1.WorkloadRoute) bool {
	return slices.Contains(route.Middlewares, app.Name+applicationAuthSuffix)
}

// withdrawStalePublicRoute closes a route published without auth once the
// Application requires it. rollout() republishes with auth, but the reconcile
// can stop before it (no Release, a failing Release); without this the old
// unauthenticated route would keep serving after a switch to IAM.
func (r *ApplicationReconciler) withdrawStalePublicRoute(ctx context.Context, app *paasv1beta1.Application) error {
	route := app.Status.Route
	if isWorker(app) || route == nil || !requiresApplicationAuth(app) || hasAuthHop(app, route) {
		return nil
	}
	if err := r.withdrawPublicRoute(ctx, app); err != nil {
		return err
	}
	app.Status.Route = nil
	return nil
}

func (r *ApplicationReconciler) withdrawPublicRoute(ctx context.Context, app *paasv1beta1.Application) error {
	if err := deleteTraefikObject(ctx, r.Client, TraefikIngressRouteGVK, app.Namespace, app.Name); err != nil {
		return err
	}
	if err := deleteTraefikObject(ctx, r.Client, TraefikMiddlewareGVK, app.Namespace, app.Name+applicationNoPrincipalSuffix); err != nil {
		return err
	}
	if err := deleteTraefikObject(ctx, r.Client, TraefikMiddlewareGVK, app.Namespace, app.Name+applicationNoTokenSuffix); err != nil {
		return err
	}
	return r.deleteAuthMiddlewares(ctx, app)
}

func (r *ApplicationReconciler) deleteAuthMiddlewares(ctx context.Context, app *paasv1beta1.Application) error {
	for _, suffix := range []string{applicationAuthSuffix, applicationHeadersSuffix} {
		if err := deleteTraefikObject(ctx, r.Client, TraefikMiddlewareGVK, app.Namespace, app.Name+suffix); err != nil {
			return err
		}
	}
	return nil
}

func deleteTraefikObject(ctx context.Context, c client.Client, gvk schema.GroupVersionKind, namespace, name string) error {
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(gvk)
	o.SetNamespace(namespace)
	o.SetName(name)
	// Without Traefik's CRDs there is nothing of ours to delete.
	if err := c.Delete(ctx, o); err != nil && !apierrors.IsNotFound(err) && !apimeta.IsNoMatchError(err) {
		return err
	}
	return nil
}

// ensureTraefikObject creates or updates a Traefik object whose whole spec the
// reconciler owns.
func (r *ApplicationReconciler) ensureTraefikObject(ctx context.Context, desired *unstructured.Unstructured) error {
	spec, _, _ := unstructured.NestedMap(desired.Object, "spec")
	return r.ensure(ctx, desired, desiredHash(spec), func(existing, want client.Object) {
		e, w := existing.(*unstructured.Unstructured), want.(*unstructured.Unstructured)
		e.Object["spec"] = w.Object["spec"]
		e.SetLabels(mergeLabels(e.GetLabels(), w.GetLabels()))
	})
}

func newApplicationTraefikObject(app *paasv1beta1.Application, gvk schema.GroupVersionKind, name string, spec map[string]any) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	o.SetGroupVersionKind(gvk)
	o.SetName(name)
	o.SetNamespace(app.Namespace)
	o.SetLabels(workloadLabels(app))
	o.SetOwnerReferences(ownerOf(app))
	return o
}

// buildApplicationNoPrincipal blanks X-Minerva-Principal-Id. It is its own
// middleware, ahead of ForwardAuth: Traefik applies customRequestHeaders in
// chain order, so blanking after the hop would erase the verified value.
func buildApplicationNoPrincipal(app *paasv1beta1.Application) *unstructured.Unstructured {
	return newApplicationTraefikObject(app, TraefikMiddlewareGVK, app.Name+applicationNoPrincipalSuffix, map[string]any{
		"headers": map[string]any{"customRequestHeaders": map[string]any{headerPrincipalID: ""}},
	})
}

// buildApplicationNoToken drops the token `minerva applications proxy` sends for workload-auth.
func buildApplicationNoToken(app *paasv1beta1.Application) *unstructured.Unstructured {
	return newApplicationTraefikObject(app, TraefikMiddlewareGVK, app.Name+applicationNoTokenSuffix, map[string]any{
		"headers": map[string]any{"customRequestHeaders": map[string]any{workloadauthProxyHeader: ""}},
	})
}

// buildApplicationAuth is the ForwardAuth hop to workload-auth, which sets the
// caller's principal id on the request it lets through. The Project id rides in
// the path, so the check is against the Application's own Project.
func buildApplicationAuth(app *paasv1beta1.Application, address string) *unstructured.Unstructured {
	url := strings.TrimSuffix(address, "/") + "/application/projects/" + app.Labels[paasv1beta1.LabelProjectID]
	return newApplicationTraefikObject(app, TraefikMiddlewareGVK, app.Name+applicationAuthSuffix, map[string]any{
		"forwardAuth": workloadForwardAuth(url),
	})
}

// forwardAuthMaxResponseBodyBytes caps the auth response Traefik buffers. workload-auth answers with
// headers and a short error, so 64 KiB is far above any real response; without a cap Traefik reads an
// unbounded body (its default -1, which Traefik 3.8 warns about).
const forwardAuthMaxResponseBodyBytes = 64 << 10

// workloadForwardAuth is the forwardAuth block of the Application and Function auth hops: the
// workload-auth address, the principal id it sets on the request, and the same posture as the
// Platform's own minerva-iam-forwardauth: an inbound X-Forwarded-* header never stands in for the
// auth call, and the response is bounded.
func workloadForwardAuth(address string) map[string]any {
	return map[string]any{
		"address":             address,
		"authResponseHeaders": []any{headerPrincipalID},
		"trustForwardHeader":  false,
		"maxResponseBodySize": int64(forwardAuthMaxResponseBodyBytes),
	}
}

// buildApplicationHeaders blanks Authorization: the caller's Bearer token is for
// the platform, not for the Application (ADR-0122 2.). It exists in IAM mode only.
func buildApplicationHeaders(app *paasv1beta1.Application) *unstructured.Unstructured {
	return newApplicationTraefikObject(app, TraefikMiddlewareGVK, app.Name+applicationHeadersSuffix, map[string]any{
		"headers": map[string]any{"customRequestHeaders": map[string]any{headerAuthorization: ""}},
	})
}

// ApplicationHostnameIndex is the cache field index over an Application's hostname label (SCALE-022).
const ApplicationHostnameIndex = "paas.dev/hostname-label"

func applicationHostnameIndexer(obj client.Object) []string {
	if label := obj.GetLabels()[paasv1beta1.LabelHostname]; label != "" {
		return []string{label}
	}
	return nil
}

// hostnameClaimants lists the Applications that carry the hostname label. With the field index
// registered (SetupWithManager) this is a lookup; without it (a client that is not cache-backed)
// it is the label scan over every Application.
func (r *ApplicationReconciler) hostnameClaimants(ctx context.Context, label string) (paasv1beta1.ApplicationList, error) {
	var apps paasv1beta1.ApplicationList
	var opt client.ListOption = client.MatchingLabels{paasv1beta1.LabelHostname: label}
	if r.HostnameIndexed {
		opt = client.MatchingFields{ApplicationHostnameIndex: label}
	}
	err := r.List(ctx, &apps, opt)
	return apps, err
}

// hostnameOf is the Application's full default hostname, or "" when it has no
// slug-derived hostname label.
func (r *ApplicationReconciler) hostnameOf(app *paasv1beta1.Application) string {
	label := app.Labels[paasv1beta1.LabelHostname]
	if label == "" {
		return ""
	}
	return label + "." + r.Config.AppsBaseDomain
}

// losesHostname reports whether another live Application claims the same
// hostname and is older (ties broken by namespace/name), so the younger
// Application yields instead of stealing the older one's route. Application
// Service checks uniqueness at create time; this is the last line of defence
// for a race between two creates (ADR-0080 1.).
func (r *ApplicationReconciler) losesHostname(ctx context.Context, app *paasv1beta1.Application) (bool, error) {
	label := app.Labels[paasv1beta1.LabelHostname]
	if label == "" {
		return false, nil
	}
	claimants, err := r.hostnameClaimants(ctx, label)
	if err != nil {
		return false, err
	}
	for i := range claimants.Items {
		other := &claimants.Items[i]
		if other.UID == app.UID && other.Namespace == app.Namespace && other.Name == app.Name {
			continue
		}
		if !other.DeletionTimestamp.IsZero() {
			continue
		}
		if claimsBefore(other, app) {
			return true, nil
		}
	}
	return false, nil
}

func claimsBefore(a, b *paasv1beta1.Application) bool {
	return claimedBefore(&a.ObjectMeta, &b.ObjectMeta)
}

// claimedBefore orders two hostname claimants by creation time, ties broken by
// namespace/name.
func claimedBefore(a, b *metav1.ObjectMeta) bool {
	if !a.CreationTimestamp.Equal(&b.CreationTimestamp) {
		return a.CreationTimestamp.Before(&b.CreationTimestamp)
	}
	return a.Namespace+"/"+a.Name < b.Namespace+"/"+b.Name
}

// ensureIngressRoute publishes the default hostname on the tenant entryPoint.
// Canary Applications route through the TraefikService Flagger manages
// (ADR-0071); others go straight to the Service.
func (r *ApplicationReconciler) ensureIngressRoute(ctx context.Context, app *paasv1beta1.Application, canaryMode bool, port int32, iam bool) error {
	host := r.hostnameOf(app)
	if host == "" {
		return nil
	}
	desired := buildIngressRoute(app, host, canaryMode, port, iam)
	spec, _, _ := unstructured.NestedMap(desired.Object, "spec")
	return r.ensure(ctx, desired, desiredHash(spec), func(existing, want client.Object) {
		e, w := existing.(*unstructured.Unstructured), want.(*unstructured.Unstructured)
		e.Object["spec"] = w.Object["spec"]
		e.SetLabels(mergeLabels(e.GetLabels(), w.GetLabels()))
	})
}

// routeFor is the backend both the default-hostname IngressRoute and
// routing-controller's custom-domain IngressRoutes target (ADR-0103): Flagger's
// TraefikService during canary mode, the Service otherwise.
func routeFor(app *paasv1beta1.Application, canaryMode bool, port int32) *paasv1beta1.WorkloadRoute {
	kind := "Service"
	if canaryMode {
		kind = "TraefikService"
	}
	return &paasv1beta1.WorkloadRoute{
		Kind: kind, Name: app.Name, Port: port,
		Middlewares: applicationPublicMiddlewares(app, requiresApplicationAuth(app)),
	}
}

func buildIngressRoute(app *paasv1beta1.Application, host string, canaryMode bool, port int32, iam bool) *unstructured.Unstructured {
	backend := map[string]any{"name": app.Name, "kind": "Service", "port": int64(port)}
	if canaryMode {
		backend = map[string]any{"name": app.Name, "kind": "TraefikService"}
	}
	rule := map[string]any{
		"kind":     "Rule",
		"match":    fmt.Sprintf("Host(`%s`)", host),
		"services": []any{backend},
	}
	if chain := applicationPublicMiddlewares(app, iam); len(chain) > 0 {
		middlewares := make([]any, len(chain))
		for i, name := range chain {
			middlewares[i] = map[string]any{"name": name}
		}
		rule["middlewares"] = middlewares
	}
	route := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"entryPoints": []any{appsEntryPoint},
		"routes":      []any{rule},
		// Empty tls selects Traefik's default certificate: the wildcard for the apps domain.
		"tls": map[string]any{},
	}}}
	route.SetGroupVersionKind(TraefikIngressRouteGVK)
	route.SetName(app.Name)
	route.SetNamespace(app.Namespace)
	route.SetLabels(workloadLabels(app))
	route.SetOwnerReferences(ownerOf(app))
	return route
}
