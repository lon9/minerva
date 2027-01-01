package orchestrator

import (
	"context"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	// functionRevisionRetention is how many of a Function's newest Revisions are
	// kept besides the ones in use: the serving Revision and a previous one to
	// roll back to (function-design.md ch.4).
	functionRevisionRetention = 2

	// knativeConfigurationLabel is set by Knative on every Revision, naming the
	// Configuration that created it.
	knativeConfigurationLabel = "serving.knative.dev/configuration"
	// knativeRevisionLabel is set by Knative on every Revision's Pods.
	knativeRevisionLabel = "serving.knative.dev/revision"
)

// FunctionRevisionGVK identifies Knative Serving's Revision.
var FunctionRevisionGVK = schema.GroupVersionKind{Group: "serving.knative.dev", Version: "v1", Kind: "Revision"}

// pruneRevisions deletes a Function's Revisions beyond the newest
// functionRevisionRetention, never the Revision serving traffic or the one
// being rolled out. Knative's config-gc skips Revisions that have no Route, and
// a Function has none (ADR-0108), so without this they would accumulate in etcd
// and in the Knative controller's memory (spike S9).
func (r *FunctionReconciler) pruneRevisions(ctx context.Context, fn *paasv1beta1.Function) error {
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(FunctionRevisionGVK.GroupVersion().WithKind("RevisionList"))
	if err := r.List(ctx, &list, client.InNamespace(fn.Namespace), client.MatchingLabels{knativeConfigurationLabel: fn.Name}); err != nil {
		return err
	}
	protected := map[string]bool{}
	for _, v := range []string{fn.Spec.ActiveVersionRef, fn.Status.CurrentVersionRef} {
		if v != "" {
			protected[fn.Name+"-"+v] = true
		}
	}
	items := list.Items
	slices.SortStableFunc(items, func(a, b unstructured.Unstructured) int {
		return b.GetCreationTimestamp().Compare(a.GetCreationTimestamp().Time) // newest first
	})
	for i := range items {
		rev := &items[i]
		if i < functionRevisionRetention || protected[rev.GetName()] {
			continue
		}
		if err := r.Delete(ctx, rev); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// releaseRetainedRevision deletes the Revision desired names when the live
// Configuration still points at a different one. Knative refuses a template
// that names an existing Revision ("already exists": the Configuration stays
// RevisionFailed and keeps the newer Revision), so rolling back to a retained
// Version needs its stale Revision gone first. The Revision being replaced is
// not the serving one: traffic follows currentVersionRef until the recreated
// Revision is Ready.
func (r *FunctionReconciler) releaseRetainedRevision(ctx context.Context, desired *unstructured.Unstructured) error {
	live := &unstructured.Unstructured{}
	live.SetGroupVersionKind(FunctionConfigurationGVK)
	if err := r.Get(ctx, client.ObjectKeyFromObject(desired), live); err != nil {
		return client.IgnoreNotFound(err)
	}
	want, _, _ := unstructured.NestedString(desired.Object, "spec", "template", "metadata", "name")
	have, _, _ := unstructured.NestedString(live.Object, "spec", "template", "metadata", "name")
	if want == "" {
		return nil
	}
	if want == have {
		template, _, _ := unstructured.NestedMap(desired.Object, "spec", "template")
		if live.GetAnnotations()[annotationDesiredHash] == desiredHash(template) {
			return nil
		}
		// The Version is the same but the template is not (e.g. the gateway URL
		// changed). Knative refuses a template change under an unchanged
		// Revision name, so the Configuration is replaced along with its Revision.
		if err := r.deleteRevision(ctx, desired.GetNamespace(), want); err != nil {
			return err
		}
		return client.IgnoreNotFound(r.Delete(ctx, live))
	}
	return r.deleteRevision(ctx, desired.GetNamespace(), want)
}

func (r *FunctionReconciler) deleteRevision(ctx context.Context, namespace, name string) error {
	stale := &unstructured.Unstructured{}
	stale.SetGroupVersionKind(FunctionRevisionGVK)
	stale.SetNamespace(namespace)
	stale.SetName(name)
	return client.IgnoreNotFound(r.Delete(ctx, stale))
}
