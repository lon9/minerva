package ctrlcache

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// RouteOnlyApplication keeps, for each cached Application, only its metadata and status.route.
// routing-controller points custom-domain routes at that backend and reads nothing else, so
// the rest of the object (spec, conditions, replica counts) is dead weight in its cache
// (IMP-19, SCALE-004). Only use it in a manager whose reconcilers never read other fields.
func RouteOnlyApplication() Narrowing {
	return func() (client.Object, cache.ByObject, error) {
		return &paasv1beta1.Application{}, cache.ByObject{Transform: func(in any) (any, error) {
			app, ok := in.(*paasv1beta1.Application)
			if !ok {
				return in, nil
			}
			return &paasv1beta1.Application{
				TypeMeta:   app.TypeMeta,
				ObjectMeta: trimmedMeta(app),
				Status:     paasv1beta1.ApplicationStatus{Route: app.Status.Route},
			}, nil
		}}, nil
	}
}

// RouteOnlyFunction is RouteOnlyApplication for Functions.
func RouteOnlyFunction() Narrowing {
	return func() (client.Object, cache.ByObject, error) {
		return &paasv1beta1.Function{}, cache.ByObject{Transform: func(in any) (any, error) {
			fn, ok := in.(*paasv1beta1.Function)
			if !ok {
				return in, nil
			}
			return &paasv1beta1.Function{
				TypeMeta:   fn.TypeMeta,
				ObjectMeta: trimmedMeta(fn),
				Status:     paasv1beta1.FunctionStatus{Route: fn.Status.Route},
			}, nil
		}}, nil
	}
}

// trimmedMeta copies the identity of an object (name, namespace, uid, resourceVersion, labels,
// deletion state) and leaves out managedFields and annotations, which can be large. A
// per-kind Transform replaces the cache's DefaultTransform, so this has to strip them itself.
func trimmedMeta(o client.Object) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name:              o.GetName(),
		Namespace:         o.GetNamespace(),
		UID:               o.GetUID(),
		ResourceVersion:   o.GetResourceVersion(),
		Generation:        o.GetGeneration(),
		Labels:            o.GetLabels(),
		DeletionTimestamp: o.GetDeletionTimestamp(),
		Finalizers:        o.GetFinalizers(),
	}
}
