// Package v1beta1 contains the paas.dev/v1beta1 CRD Go types for the
// application execution platform (docs/design/application-execution-design.md, ch.3).
//
// +kubebuilder:object:generate=true
// +groupName=paas.dev
package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	// GroupVersion is the group/version used to register these objects.
	GroupVersion = schema.GroupVersion{Group: "paas.dev", Version: "v1beta1"}

	// schemeBuilder collects what the types in this package add to a runtime.Scheme.
	schemeBuilder runtime.SchemeBuilder

	// AddToScheme registers the types in this package with a runtime.Scheme.
	AddToScheme = schemeBuilder.AddToScheme
)

// register queues objs (and the group's list/watch option kinds) for AddToScheme. The *_types.go files call it
// from init().
func register(objs ...runtime.Object) {
	schemeBuilder.Register(func(scheme *runtime.Scheme) error {
		scheme.AddKnownTypes(GroupVersion, objs...)
		metav1.AddToGroupVersion(scheme, GroupVersion)
		return nil
	})
}
