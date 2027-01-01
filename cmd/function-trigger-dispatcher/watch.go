package main

import (
	"context"
	"fmt"

	"k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
)

// watchFunctions follows Functions through an informer and returns a reader
// served from it plus a channel that receives (coalesced) whenever a change
// could alter the triggers: a Function added or removed, or its spec, labels or
// deletion changed. Status writes, which this process makes itself, do not fire it.
func watchFunctions(ctx context.Context) (client.Reader, <-chan struct{}, error) {
	c, err := kubeclient.NewCache()
	if err != nil {
		return nil, nil, err
	}
	informer, err := c.GetInformer(ctx, &paasv1beta1.Function{})
	if err != nil {
		return nil, nil, fmt.Errorf("function informer: %w", err)
	}
	events := make(chan struct{}, 1)
	nudge := func() {
		select {
		case events <- struct{}{}:
		default: // one is already pending; it will see the latest state
		}
	}
	if _, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { nudge() },
		DeleteFunc: func(any) { nudge() },
		UpdateFunc: func(oldObj, newObj any) {
			if functionTriggersMayDiffer(oldObj, newObj) {
				nudge()
			}
		},
	}); err != nil {
		return nil, nil, fmt.Errorf("function event handler: %w", err)
	}
	go func() { _ = c.Start(ctx) }()
	if !c.WaitForCacheSync(ctx) {
		return nil, nil, fmt.Errorf("function cache did not sync")
	}
	return c, events, nil
}

func functionTriggersMayDiffer(oldObj, newObj any) bool {
	o, ok1 := oldObj.(*paasv1beta1.Function)
	n, ok2 := newObj.(*paasv1beta1.Function)
	if !ok1 || !ok2 {
		return true
	}
	return o.Generation != n.Generation ||
		(o.DeletionTimestamp == nil) != (n.DeletionTimestamp == nil) ||
		o.Labels[paasv1beta1.LabelProjectID] != n.Labels[paasv1beta1.LabelProjectID]
}
