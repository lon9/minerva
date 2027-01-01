package join

import (
	"context"
	"encoding/base64"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// fieldManager owns what join applies.
const fieldManager = "minerva-join"

func apply(ctx context.Context, cluster Objects, manager string, objects ...*unstructured.Unstructured) error {
	for _, o := range objects {
		if err := cluster.Apply(ctx, manager, o); err != nil {
			return fmt.Errorf("apply %s %s/%s: %w", o.GetKind(), o.GetNamespace(), o.GetName(), err)
		}
	}
	return nil
}

// waitReady polls until ready accepts the object. Errors of a read, a missing
// object among them, are waited out too.
func (r *run) waitReady(ctx context.Context, cluster Objects, apiVersion, kind, namespace, name string,
	ready func(*unstructured.Unstructured) bool) error {
	ctx, cancel := context.WithTimeout(ctx, r.opts.WaitTimeout)
	defer cancel()
	ticker := time.NewTicker(r.opts.PollInterval)
	defer ticker.Stop()
	var last error
	for {
		o, err := cluster.Get(ctx, apiVersion, kind, namespace, name)
		switch {
		case err == nil && ready(o):
			return nil
		case err == nil:
			last = nil
		case ctx.Err() == nil:
			last = err
		}
		select {
		case <-ctx.Done():
			if last != nil {
				return fmt.Errorf("%s %s/%s is not ready: %w", kind, namespace, name, last)
			}
			return fmt.Errorf("%s %s/%s is not ready after %s", kind, namespace, name, r.opts.WaitTimeout)
		case <-ticker.C:
		}
	}
}

// retry repeats fn until it succeeds, for an apply that an admission webhook
// which is still starting refuses.
func (r *run) retry(ctx context.Context, fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, r.opts.WaitTimeout)
	defer cancel()
	ticker := time.NewTicker(r.opts.PollInterval)
	defer ticker.Stop()
	var last error
	for {
		err := fn(ctx)
		if err == nil {
			return nil
		}
		// An attempt that the deadline cut short says nothing.
		if ctx.Err() == nil {
			last = err
		}
		select {
		case <-ctx.Done():
			if last == nil {
				return err
			}
			return last
		case <-ticker.C:
		}
	}
}

// conditionTrue says whether the condition holds for the object's current
// generation.
func conditionTrue(o *unstructured.Unstructured, conditionType string) bool {
	conditions, _, _ := unstructured.NestedSlice(o.Object, "status", "conditions")
	for _, raw := range conditions {
		condition, ok := raw.(map[string]any)
		if !ok || condition["type"] != conditionType {
			continue
		}
		observed, found, _ := unstructured.NestedInt64(condition, "observedGeneration")
		return condition["status"] == "True" && (!found || observed >= o.GetGeneration())
	}
	return false
}

func (r *run) waitCertificate(ctx context.Context, cluster Objects, namespace, name string) error {
	return r.waitReady(ctx, cluster, "cert-manager.io/v1", "Certificate", namespace, name,
		func(o *unstructured.Unstructured) bool { return conditionTrue(o, "Ready") })
}

// rolledOut says whether every replica of the Deployment is of its current
// template and available.
func rolledOut(o *unstructured.Unstructured) bool {
	wanted, found, _ := unstructured.NestedInt64(o.Object, "spec", "replicas")
	if !found {
		wanted = 1
	}
	status := func(field string) int64 {
		value, _, _ := unstructured.NestedInt64(o.Object, "status", field)
		return value
	}
	return status("observedGeneration") >= o.GetGeneration() && status("updatedReplicas") >= wanted &&
		status("replicas") == status("updatedReplicas") && status("availableReplicas") >= wanted
}

// secretData reads the fields of a Secret, all of which must be there.
func secretData(ctx context.Context, cluster Objects, namespace, name string, fields ...string) (map[string]string, error) {
	o, err := cluster.Get(ctx, "v1", "Secret", namespace, name)
	if err != nil {
		return nil, fmt.Errorf("read Secret %s/%s: %w", namespace, name, err)
	}
	data := map[string]string{}
	for _, field := range fields {
		encoded, _, _ := unstructured.NestedString(o.Object, "data", field)
		value, err := base64.StdEncoding.DecodeString(encoded)
		// The error of a decode could quote the value.
		if err != nil || len(value) == 0 {
			return nil, fmt.Errorf("secret %s/%s has no usable %s", namespace, name, field)
		}
		data[field] = string(value)
	}
	return data, nil
}
