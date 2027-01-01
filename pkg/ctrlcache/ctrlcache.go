// Package ctrlcache builds the informer-cache options of the controller managers (IMP-19, SCALE-004).
//
// A manager's cache holds every object of every watched kind in the whole cluster. Pods are
// the worst case: the controllers only care about the ones they created, but the cache would
// hold every tenant, system and Build Pod. Narrowing is done by label, so every read through
// the cache sees only the labelled subset. A caller that needs the rest must use an API reader.
package ctrlcache

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Narrowing restricts what the cache keeps for one kind.
type Narrowing func() (client.Object, cache.ByObject, error)

// PodsWithLabel keeps only Pods that carry the label key (with any value).
func PodsWithLabel(key string) Narrowing {
	return func() (client.Object, cache.ByObject, error) {
		req, err := labels.NewRequirement(key, selection.Exists, nil)
		if err != nil {
			return nil, cache.ByObject{}, fmt.Errorf("label %q: %w", key, err)
		}
		return &corev1.Pod{}, cache.ByObject{Label: labels.NewSelector().Add(*req)}, nil
	}
}

// Options returns cache options that apply the narrowings and drop managedFields from every
// cached object (the largest part of most objects, and unused by the controllers).
func Options(narrowings ...Narrowing) (cache.Options, error) {
	byObject := map[client.Object]cache.ByObject{}
	for _, n := range narrowings {
		obj, by, err := n()
		if err != nil {
			return cache.Options{}, err
		}
		byObject[obj] = by
	}
	opts := cache.Options{DefaultTransform: cache.TransformStripManagedFields()}
	if len(byObject) > 0 {
		opts.ByObject = byObject
	}
	return opts, nil
}
