package routing

import (
	"context"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/idfmt"
)

// KubeClients hands out the client of a workload cluster (ADR-0097).
// *kubeclient.Registry implements it.
type KubeClients interface {
	Client(clusterID string) (client.Client, error)
}

// CustomDomainObjectName is the name of the CustomDomain CRD of a claim. It is
// keyed by the claim id, not the hostname, so a hostname that changes hands
// never reuses an object.
func CustomDomainObjectName(domainID string) string { return "cd-" + domainID }

// KubeTargetDirectory reads Applications and Functions straight from the
// workload cluster, like Release Service does (the CRD is the source of truth).
type KubeTargetDirectory struct {
	Clusters ClusterResolver
	Kube     KubeClients
}

var _ TargetDirectory = (*KubeTargetDirectory)(nil)

// Lookup returns the target's default hostname. The Environment must belong to
// projectID; a foreign or missing one reads as a missing target so ids do not
// leak across projects.
func (d *KubeTargetDirectory) Lookup(ctx context.Context, projectID, environmentID string, target Target) (TargetInfo, error) {
	clusterID, err := d.Clusters.ClusterID(ctx, projectID)
	if err != nil {
		return TargetInfo{}, fmt.Errorf("routing: resolve cluster of project %s: %w", projectID, err)
	}
	c, err := d.Kube.Client(clusterID)
	if err != nil {
		return TargetInfo{}, fmt.Errorf("routing: client of cluster %s: %w", clusterID, err)
	}
	var env paasv1beta1.Environment
	err = c.Get(ctx, types.NamespacedName{Name: paasv1beta1.NamespaceName(environmentID)}, &env)
	if apierrors.IsNotFound(err) || (err == nil && env.Spec.ProjectID != projectID) {
		return TargetInfo{}, ErrTargetNotFound
	}
	if err != nil {
		return TargetInfo{}, fmt.Errorf("routing: get environment %s: %w", environmentID, err)
	}
	key := types.NamespacedName{Namespace: env.Name, Name: target.ID}
	switch target.Kind {
	case routingrepo.TargetKindApplication:
		return lookupApplication(ctx, c, key)
	case routingrepo.TargetKindFunction:
		return lookupFunction(ctx, c, key)
	default:
		return TargetInfo{}, fmt.Errorf("routing: unsupported target kind %q", target.Kind)
	}
}

func lookupApplication(ctx context.Context, c client.Client, key types.NamespacedName) (TargetInfo, error) {
	var app paasv1beta1.Application
	err := c.Get(ctx, key, &app)
	if apierrors.IsNotFound(err) {
		return TargetInfo{}, ErrTargetNotFound
	}
	if err != nil {
		return TargetInfo{}, fmt.Errorf("routing: get application %s: %w", key.Name, err)
	}
	if app.Spec.Kind == paasv1beta1.ApplicationKindWorker {
		return TargetInfo{}, ErrNotWebApplication
	}
	if app.Status.Hostname == "" {
		// The CNAME target is the default hostname; without it there is nothing to point at.
		return TargetInfo{}, fmt.Errorf("%w: the application has no default hostname yet", ErrInvalidState)
	}
	return TargetInfo{Hostname: app.Status.Hostname}, nil
}

func lookupFunction(ctx context.Context, c client.Client, key types.NamespacedName) (TargetInfo, error) {
	var fn paasv1beta1.Function
	err := c.Get(ctx, key, &fn)
	if apierrors.IsNotFound(err) {
		return TargetInfo{}, ErrTargetNotFound
	}
	if err != nil {
		return TargetInfo{}, fmt.Errorf("routing: get function %s: %w", key.Name, err)
	}
	if fn.Status.Hostname == "" {
		return TargetInfo{}, fmt.Errorf("%w: the function has no default hostname yet", ErrInvalidState)
	}
	return TargetInfo{Hostname: fn.Status.Hostname}, nil
}

// KubeRealizer writes and removes the CustomDomain CRD of a verified claim in
// the Environment's Namespace of the claim's cluster.
type KubeRealizer struct {
	Kube KubeClients
}

var _ Realizer = (*KubeRealizer)(nil)

// Realize creates the CustomDomain, or re-points an existing one at the claim's
// target. The hostname and project are immutable in the CRD.
func (r *KubeRealizer) Realize(ctx context.Context, d routingrepo.CustomDomain) error {
	c, err := r.Kube.Client(d.ClusterID)
	if err != nil {
		return fmt.Errorf("routing: client of cluster %s: %w", d.ClusterID, err)
	}
	desired := paasv1beta1.CustomDomainSpec{ProjectID: d.ProjectID, Hostname: d.Hostname, TargetRef: paasv1beta1.CustomDomainTargetRef{Kind: d.TargetKind, Name: d.TargetID}}
	key := types.NamespacedName{Namespace: paasv1beta1.NamespaceName(d.EnvironmentID), Name: CustomDomainObjectName(d.ID)}
	var existing paasv1beta1.CustomDomain
	err = c.Get(ctx, key, &existing)
	if apierrors.IsNotFound(err) {
		err = c.Create(ctx, &paasv1beta1.CustomDomain{
			Namespace: key.Namespace, Name: key.Name,
			Spec: desired,
		})
		if err != nil {
			return fmt.Errorf("routing: create CustomDomain %s: %w", key, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("routing: get CustomDomain %s: %w", key, err)
	}
	if existing.Spec == desired {
		return nil
	}
	existing.Spec = desired
	if err := c.Update(ctx, &existing); err != nil {
		return fmt.Errorf("routing: update CustomDomain %s: %w", key, err)
	}
	return nil
}

// Unrealize deletes the CustomDomain; routing-controller's finalizer removes the
// route and certificate. A CRD that is already gone is success.
func (r *KubeRealizer) Unrealize(ctx context.Context, d routingrepo.CustomDomain) error {
	c, err := r.Kube.Client(d.ClusterID)
	if err != nil {
		return fmt.Errorf("routing: client of cluster %s: %w", d.ClusterID, err)
	}
	obj := &paasv1beta1.CustomDomain{
		Namespace: paasv1beta1.NamespaceName(d.EnvironmentID), Name: CustomDomainObjectName(d.ID)}
	// Foreground: the CRD stays until its Certificate and IngressRoute are gone,
	// so "CRD not found" means the route no longer serves (the Syncer relies on it
	// before it frees the hostname).
	if err := c.Delete(ctx, obj, client.PropagationPolicy(metav1.DeletePropagationForeground)); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("routing: delete CustomDomain %s/%s: %w", obj.Namespace, obj.Name, err)
	}
	return nil
}

// KubeCertificateReader reads the certificate expiry that routing-controller
// publishes on the CustomDomain status.
type KubeCertificateReader struct {
	Kube KubeClients
}

var _ CertificateReader = (*KubeCertificateReader)(nil)

// CertificateNotAfter returns nil until a certificate has been issued, and
// also while the CRD does not exist yet.
func (r *KubeCertificateReader) CertificateNotAfter(ctx context.Context, d routingrepo.CustomDomain) (*time.Time, error) {
	crd, found, err := getCustomDomainCRD(ctx, r.Kube, d)
	if err != nil || !found {
		return nil, err
	}
	return certificateNotAfter(crd), nil
}

// KubeRealizationReader reads a domain's CustomDomain CRD status from its cluster.
type KubeRealizationReader struct {
	Kube KubeClients
}

var _ RealizationReader = (*KubeRealizationReader)(nil)

// Realization reports whether the CRD exists and whether routing-controller
// has made both the certificate and the route ready for its current generation.
func (r *KubeRealizationReader) Realization(ctx context.Context, d routingrepo.CustomDomain) (Realization, error) {
	crd, found, err := getCustomDomainCRD(ctx, r.Kube, d)
	if err != nil || !found {
		return Realization{}, err
	}
	return Realization{
		Exists: true,
		Ready: conditionTrueFor(crd, paasv1beta1.ConditionCertificateReady) &&
			conditionTrueFor(crd, paasv1beta1.ConditionRouteReady),
		FailureMessage: certificateFailureMessage(crd),
		NotAfter:       certificateNotAfter(crd),
	}, nil
}

// getCustomDomainCRD fetches the CustomDomain CRD of a domain from its
// cluster; found is false (with a nil error) while the CRD does not exist.
func getCustomDomainCRD(ctx context.Context, kube KubeClients, d routingrepo.CustomDomain) (crd paasv1beta1.CustomDomain, found bool, err error) {
	c, err := kube.Client(d.ClusterID)
	if err != nil {
		return crd, false, fmt.Errorf("routing: client of cluster %s: %w", d.ClusterID, err)
	}
	err = c.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(d.EnvironmentID), Name: CustomDomainObjectName(d.ID)}, &crd)
	if apierrors.IsNotFound(err) {
		return crd, false, nil
	}
	if err != nil {
		return crd, false, fmt.Errorf("routing: get CustomDomain for %s: %w", d.ID, err)
	}
	return crd, true, nil
}

// certificateFailureMessage is the message of a current-generation false
// CertificateReady condition, bounded because it ends up in a database column.
func certificateFailureMessage(crd paasv1beta1.CustomDomain) string {
	c := apimeta.FindStatusCondition(crd.Status.Conditions, paasv1beta1.ConditionCertificateReady)
	if c == nil || c.Status != metav1.ConditionFalse || c.ObservedGeneration != crd.Generation {
		return ""
	}
	return idfmt.TruncateUTF8(c.Message, maxFailureMessageBytes)
}

const maxFailureMessageBytes = 512

func certificateNotAfter(crd paasv1beta1.CustomDomain) *time.Time {
	if crd.Status.Certificate == nil || crd.Status.Certificate.NotAfter == nil {
		return nil
	}
	t := crd.Status.Certificate.NotAfter.Time
	return &t
}

func conditionTrueFor(crd paasv1beta1.CustomDomain, conditionType string) bool {
	c := apimeta.FindStatusCondition(crd.Status.Conditions, conditionType)
	return c != nil && c.Status == metav1.ConditionTrue && c.ObservedGeneration == crd.Generation
}
