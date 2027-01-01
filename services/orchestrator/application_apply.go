package orchestrator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func desiredHash(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		// The inputs are plain API structs and maps; failing to marshal them is a programming error.
		panic(fmt.Sprintf("orchestrator: hashing desired state: %v", err))
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// ensure creates desired, or - only if its hash differs from the one recorded
// on the existing object - lets sync copy the desired fields onto it.
func (r *ApplicationReconciler) ensure(ctx context.Context, desired client.Object, hash string, sync func(existing, desired client.Object)) error {
	return ensureObject(ctx, r.Client, desired, hash, sync)
}

func ensureObject(ctx context.Context, c client.Client, desired client.Object, hash string, sync func(existing, desired client.Object)) error {
	setHash := func(o client.Object) {
		ann := o.GetAnnotations()
		if ann == nil {
			ann = map[string]string{}
		}
		ann[annotationDesiredHash] = hash
		o.SetAnnotations(ann)
	}
	existing := desired.DeepCopyObject().(client.Object)
	err := c.Get(ctx, client.ObjectKeyFromObject(desired), existing)
	if apierrors.IsNotFound(err) {
		setHash(desired)
		return c.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	if existing.GetAnnotations()[annotationDesiredHash] == hash {
		return nil
	}
	sync(existing, desired)
	setHash(existing)
	return c.Update(ctx, existing)
}

// deploymentHashes are the hashes recorded on a Deployment while it runs and while it is
// suspended. Only a Deployment with a Volume sets a strategy (Recreate); the rest keep the API
// server's default, so their hashes, and with them their rollout state, are what they were
// before strategies were managed.
func deploymentHashes(d *appsv1.Deployment) (running, suspended string) {
	if d.Spec.Strategy.Type == "" {
		return desiredHash(d.Spec.Template), desiredHash([]any{d.Spec.Template, annotationSuspended})
	}
	return desiredHash([]any{d.Spec.Template, d.Spec.Strategy}),
		desiredHash([]any{d.Spec.Template, d.Spec.Strategy, annotationSuspended})
}

// ensureDeployment writes the pod template and strategy only. Replicas belong to the HPA
// (or Flagger, which scales the original Deployment to zero), and the selector
// is immutable. The one exception is a suspend/resume transition: suspending
// zeroes the replicas, and resuming restores them unless Flagger owns the
// original Deployment (canaryMode), where they stay at zero.
func (r *ApplicationReconciler) ensureDeployment(ctx context.Context, desired *appsv1.Deployment, canaryMode bool) error {
	hash, suspendedHash := deploymentHashes(desired)
	if desired.Annotations[annotationSuspended] != "" {
		hash = suspendedHash
	}
	return r.ensure(ctx, desired, hash, func(existing, want client.Object) {
		e, w := existing.(*appsv1.Deployment), want.(*appsv1.Deployment)
		e.Spec.Template = w.Spec.Template
		e.Spec.Strategy = w.Spec.Strategy
		e.Labels = mergeLabels(e.Labels, w.Labels)
		wasSuspended := e.Annotations[annotationSuspended] != ""
		nowSuspended := w.Annotations[annotationSuspended] != ""
		if wasSuspended == nowSuspended {
			return
		}
		if nowSuspended {
			e.Spec.Replicas = w.Spec.Replicas
			e.Annotations = mergeLabels(e.Annotations, w.Annotations)
			return
		}
		if !canaryMode {
			e.Spec.Replicas = w.Spec.Replicas
		}
		delete(e.Annotations, annotationSuspended)
	})
}

// scalePrimary sets the replicas of Flagger's primary Deployment, which the
// Orchestrator otherwise leaves alone. It is a no-op while Flagger has not
// created one.
func (r *ApplicationReconciler) scalePrimary(ctx context.Context, app *paasv1beta1.Application, replicas int32) error {
	var d appsv1.Deployment
	err := r.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: app.Name + "-primary"}, &d)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if d.Spec.Replicas != nil && *d.Spec.Replicas == replicas {
		return nil
	}
	d.Spec.Replicas = &replicas
	return r.Update(ctx, &d)
}

func isCanarySuspended(c *unstructured.Unstructured) bool {
	if c == nil {
		return false
	}
	suspended, _, _ := unstructured.NestedBool(c.Object, "spec", "suspend")
	return suspended
}

// ensureServiceAccount creates the Application's ServiceAccount once; the
// Pod's projected token is minted for it and setAppStatus reports its name.
func (r *ApplicationReconciler) ensureServiceAccount(ctx context.Context, app *paasv1beta1.Application) error {
	desired := buildServiceAccount(app)
	err := r.Create(ctx, desired)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	return nil
}

func (r *ApplicationReconciler) ensureService(ctx context.Context, desired *corev1.Service) error {
	return r.ensure(ctx, desired, desiredHash(desired.Spec), func(existing, want client.Object) {
		e, w := existing.(*corev1.Service), want.(*corev1.Service)
		e.Spec.Selector = w.Spec.Selector
		e.Spec.Ports = w.Spec.Ports
	})
}

// applyWorkerService keeps a worker's ClusterIP Service, and the alias that
// lets its name reach it, in step with its Release (ADR-0177): present while
// the Release declares a port, removed when it does not.
func (r *ApplicationReconciler) applyWorkerService(ctx context.Context, app *paasv1beta1.Application, rel *paasv1beta1.Release) error {
	if rel.Spec.Container.Port == 0 {
		if err := r.deleteOwnedService(ctx, app, app.Name); err != nil {
			return err
		}
		return r.deleteOwnedService(ctx, app, app.Spec.Name)
	}
	if err := r.ensureService(ctx, buildService(app, rel)); err != nil {
		return err
	}
	return r.ensureNameAlias(ctx, app)
}

// ensureNameAlias lets the Application's name resolve to its Service, whose
// own name is the Application's id: a worker such as a database is reached as
// "postgres:5432" (ADR-0174). A Service of that name that is not ours is left
// alone, and the Application stays reachable by its id.
func (r *ApplicationReconciler) ensureNameAlias(ctx context.Context, app *paasv1beta1.Application) error {
	alias := buildNameAlias(app)
	var existing corev1.Service
	err := r.Get(ctx, client.ObjectKeyFromObject(alias), &existing)
	if err == nil && !metav1.IsControlledBy(&existing, app) {
		return nil
	}
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return r.ensure(ctx, alias, desiredHash(alias.Spec), func(existing, want client.Object) {
		existing.(*corev1.Service).Spec.ExternalName = want.(*corev1.Service).Spec.ExternalName
	})
}

// deleteOwnedService removes the Service of this name if the Application made it.
func (r *ApplicationReconciler) deleteOwnedService(ctx context.Context, app *paasv1beta1.Application, name string) error {
	var existing corev1.Service
	err := r.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: name}, &existing)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !metav1.IsControlledBy(&existing, app) {
		return nil
	}
	return client.IgnoreNotFound(r.Delete(ctx, &existing))
}

// applyHPA creates or updates the HPA for the scaling policy and removes ours
// when the policy is gone.
func (r *ApplicationReconciler) applyHPA(ctx context.Context, app *paasv1beta1.Application) error {
	desired := buildHPA(app)
	if desired != nil {
		return r.ensure(ctx, desired, desiredHash(desired.Spec), func(existing, want client.Object) {
			existing.(*autoscalingv2.HorizontalPodAutoscaler).Spec = want.(*autoscalingv2.HorizontalPodAutoscaler).Spec
		})
	}
	var existing autoscalingv2.HorizontalPodAutoscaler
	err := r.Get(ctx, client.ObjectKeyFromObject(app), &existing)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !metav1.IsControlledBy(&existing, app) {
		return nil
	}
	return client.IgnoreNotFound(r.Delete(ctx, &existing))
}

func (r *ApplicationReconciler) applyCanary(ctx context.Context, desired *unstructured.Unstructured) error {
	spec, _, _ := unstructured.NestedMap(desired.Object, "spec")
	hash := desiredHash([]any{spec, desired.GetAnnotations()[annotationSkipAnalysisRelease]})
	return r.ensure(ctx, desired, hash, func(existing, want client.Object) {
		e, w := existing.(*unstructured.Unstructured), want.(*unstructured.Unstructured)
		e.Object["spec"] = w.Object["spec"]
		ann := e.GetAnnotations()
		if ann == nil {
			ann = map[string]string{}
		}
		delete(ann, annotationSkipAnalysisRelease)
		if v, ok := w.GetAnnotations()[annotationSkipAnalysisRelease]; ok {
			ann[annotationSkipAnalysisRelease] = v
		}
		e.SetAnnotations(ann)
	})
}

func mergeLabels(existing, desired map[string]string) map[string]string {
	out := make(map[string]string, len(existing)+len(desired))
	maps.Copy(out, existing)
	maps.Copy(out, desired)
	return out
}
