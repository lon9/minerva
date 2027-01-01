package trigger

import (
	"context"
	"fmt"

	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
)

const (
	defaultBatchSize = 1
	defaultPath      = "/"
)

// ListSpecs returns every PubSub trigger of every live Function in the cluster.
// A Function being deleted, or without its project label, serves no triggers.
func ListSpecs(ctx context.Context, c client.Reader) ([]Spec, error) {
	var list paasv1beta1.FunctionList
	var specs []Spec
	err := kubeclient.EachPage(ctx, c, &list, kubeclient.DefaultPageSize, func() error {
		for i := range list.Items {
			fn := &list.Items[i]
			project := fn.Labels[paasv1beta1.LabelProjectID]
			if fn.DeletionTimestamp != nil || project == "" {
				continue
			}
			for _, t := range fn.Spec.Triggers {
				if t.Type != paasv1beta1.FunctionTriggerTypePubSub {
					continue
				}
				spec := Spec{
					Key:          Key{Namespace: fn.Namespace, Function: fn.Name, Trigger: t.Name},
					ProjectID:    project,
					Topic:        t.Topic,
					Subscription: t.Subscription,
					Path:         t.Path,
					BatchSize:    int(t.BatchSize),
				}
				if spec.Path == "" {
					spec.Path = defaultPath
				}
				if spec.BatchSize == 0 {
					spec.BatchSize = defaultBatchSize
				}
				specs = append(specs, spec)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("trigger: list functions: %w", err)
	}
	return specs, nil
}

// FunctionURL is the Function's in-cluster address: the ExternalName Service in
// front of the internal entryPoint, which needs no credentials (ADR-0111). It is
// the same address a schedule's invoker calls.
func FunctionURL(s Spec) string {
	return "http://" + s.Key.Function + "." + s.Key.Namespace + ".svc" + s.Path
}
