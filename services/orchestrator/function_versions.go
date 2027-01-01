package orchestrator

import (
	"context"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// functionVersionRetention is how many of a Function's newest FunctionVersions
// are kept besides the ones in use (ADR-0109, same as Release retention in
// ADR-0083).
const functionVersionRetention = 10

// pruneFunctionVersions deletes a Function's FunctionVersions beyond the newest
// functionVersionRetention, never the active one or the one serving traffic.
// Deleting a Version also releases its Build for the Build TTL GC, which skips
// Builds a FunctionVersion still references (ADR-0083).
func (r *FunctionReconciler) pruneFunctionVersions(ctx context.Context, fn *paasv1beta1.Function) error {
	var list paasv1beta1.FunctionVersionList
	if err := r.List(ctx, &list, client.InNamespace(fn.Namespace)); err != nil {
		return err
	}
	items := make([]paasv1beta1.FunctionVersion, 0, len(list.Items))
	for _, ver := range list.Items {
		if ver.Spec.FunctionRef == fn.Name {
			items = append(items, ver)
		}
	}
	slices.SortStableFunc(items, func(a, b paasv1beta1.FunctionVersion) int {
		return b.CreationTimestamp.Compare(a.CreationTimestamp.Time) // newest first
	})
	for i := functionVersionRetention; i < len(items); i++ {
		ver := &items[i]
		if ver.Name == fn.Spec.ActiveVersionRef || ver.Name == fn.Status.CurrentVersionRef {
			continue
		}
		if err := r.Delete(ctx, ver); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}
