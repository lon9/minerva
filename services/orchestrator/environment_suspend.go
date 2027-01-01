package orchestrator

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// environmentSuspended reports whether the Environment that owns namespace is suspended
// (Environment.spec.suspended, DES-20). The Environment CR is named after its Namespace. A missing
// Environment is not suspended: the workload kinds are reconciled in tests and bootstraps without one.
func environmentSuspended(ctx context.Context, c client.Reader, namespace string) (bool, error) {
	var env paasv1beta1.Environment
	if err := c.Get(ctx, types.NamespacedName{Name: namespace}, &env); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("read environment %s: %w", namespace, err)
	}
	return env.Spec.Suspended, nil
}

// environmentToRequests wakes every object of list's kind in the Environment's Namespace when the
// Environment changes, so a suspend or resume reaches the workloads without waiting for a resync.
func environmentToRequests(c client.Reader, newList func() client.ObjectList) func(context.Context, client.Object) []ctrl.Request {
	return func(ctx context.Context, obj client.Object) []ctrl.Request {
		list := newList()
		if err := c.List(ctx, list, client.InNamespace(obj.GetName())); err != nil {
			log.FromContext(ctx).Error(err, "listing workloads for Environment", "environment", obj.GetName())
			return nil
		}
		items, err := apimeta.ExtractList(list)
		if err != nil {
			log.FromContext(ctx).Error(err, "reading workloads for Environment", "environment", obj.GetName())
			return nil
		}
		var reqs []ctrl.Request
		for _, item := range items {
			if o, ok := item.(client.Object); ok {
				reqs = append(reqs, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: o.GetNamespace(), Name: o.GetName()}})
			}
		}
		return reqs
	}
}
