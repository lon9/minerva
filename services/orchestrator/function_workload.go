package orchestrator

import (
	"strconv"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	// functionRunAsUser is the uid Function Pods run as. Knative's
	// secure-pod-defaults adds runAsNonRoot, so an image that would start as
	// root (or names its USER) needs a numeric uid to be forced; 65532 is the
	// conventional "nonroot" and the value the spike validated (S2).
	functionRunAsUser = 65532

	// Knative autoscaling annotations on the Revision template.
	annotationKnativeMinScale = "autoscaling.knative.dev/min-scale"
	annotationKnativeMaxScale = "autoscaling.knative.dev/max-scale"
)

// FunctionConfigurationGVK identifies Knative Serving's Configuration. A Function
// is a Configuration, never a Knative Service: no Route means no Knative Ingress,
// so the platform's own IngressRoutes are the only way in (ADR-0108).
var FunctionConfigurationGVK = schema.GroupVersionKind{Group: "serving.knative.dev", Version: "v1", Kind: "Configuration"}

// functionRevisionName is the Revision the Configuration is pinned to for a
// Version. The IngressRoute backend and the activator headers name it, so it
// must be derivable from the FunctionVersion alone (function-design.md ch.4).
func functionRevisionName(fn *paasv1beta1.Function, ver *paasv1beta1.FunctionVersion) string {
	return fn.Name + "-" + ver.Name
}

func functionLabels(fn *paasv1beta1.Function) map[string]string {
	return map[string]string{
		paasv1beta1.LabelProjectID:     fn.Labels[paasv1beta1.LabelProjectID],
		paasv1beta1.LabelEnvironmentID: fn.Labels[paasv1beta1.LabelEnvironmentID],
		paasv1beta1.LabelFunctionID:    fn.Name,
		paasv1beta1.LabelWorkloadKind:  paasv1beta1.WorkloadKindFunction,
		paasv1beta1.LabelWorkloadID:    fn.Name,
	}
}

func functionOwner(fn *paasv1beta1.Function) []metav1.OwnerReference {
	return []metav1.OwnerReference{{
		APIVersion:         paasv1beta1.GroupVersion.String(),
		Kind:               "Function",
		Name:               fn.Name,
		UID:                fn.UID,
		Controller:         new(true),
		BlockOwnerDeletion: new(true),
	}}
}

// buildFunctionServiceAccount renders the Function's dedicated ServiceAccount,
// unprivileged like an Application's (ADR-0063).
func buildFunctionServiceAccount(fn *paasv1beta1.Function) *corev1.ServiceAccount {
	return &corev1.ServiceAccount{
		Name: fn.Name, Namespace: fn.Namespace, Labels: functionLabels(fn), OwnerReferences: functionOwner(fn),
		AutomountServiceAccountToken: new(false),
	}
}

// buildFunctionConfiguration renders the Knative Configuration for the active
// FunctionVersion. Knative's secure-pod-defaults supplies seccomp, dropped
// capabilities and runAsNonRoot, so only gVisor and the uid are written here.
func buildFunctionConfiguration(fn *paasv1beta1.Function, ver *paasv1beta1.FunctionVersion, imageRef, tokenAudience, gatewayURL string, cfg *paasv1beta1.ConfigRevision) *unstructured.Unstructured {
	container := corev1.Container{
		Name:         containerName,
		Image:        imageRef,
		Command:      ver.Spec.Container.Command,
		Args:         ver.Spec.Container.Args,
		VolumeMounts: []corev1.VolumeMount{{Name: workloadTokenVolume, MountPath: workloadTokenMountPath, ReadOnly: true}},
	}
	container.Env, container.EnvFrom = buildEnv(ver.Spec.Container.Env, cfg)
	container.Env = append(platformEnv(fn.Labels, gatewayURL), container.Env...)
	if r := fn.Spec.Resources; r != nil {
		container.Resources = corev1.ResourceRequirements{Requests: r.Requests, Limits: r.Limits}
	}
	podSpec := map[string]any{
		"containerConcurrency": int64(fn.Spec.Concurrency),
		"timeoutSeconds":       int64(fn.Spec.TimeoutSeconds),
		"serviceAccountName":   fn.Name,
		"runtimeClassName":     runtimeClassGVisor,
		"securityContext":      map[string]any{"runAsUser": int64(functionRunAsUser)},
		"containers":           []any{toUnstructuredMap(&container)},
		"volumes":              []any{toUnstructuredMap(new(workloadTokenVolumeFor(tokenAudience)))},
	}
	c := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{"template": map[string]any{
			"metadata": map[string]any{
				"name":   functionRevisionName(fn, ver),
				"labels": stringMapToAny(functionLabels(fn)),
				"annotations": map[string]any{
					annotationKnativeMinScale: strconv.Itoa(int(fn.Spec.Scaling.MinInstances)),
					annotationKnativeMaxScale: strconv.Itoa(int(fn.Spec.Scaling.MaxInstances)),
				},
			},
			"spec": podSpec,
		}},
	}}
	c.SetGroupVersionKind(FunctionConfigurationGVK)
	c.SetName(fn.Name)
	c.SetNamespace(fn.Namespace)
	c.SetLabels(functionLabels(fn))
	c.SetOwnerReferences(functionOwner(fn))
	return c
}

// toUnstructuredMap converts a typed core object into the generic form a
// Knative template embeds. The inputs are plain API structs, so a conversion
// failure is a programming error.
func toUnstructuredMap(obj any) map[string]any {
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		panic("orchestrator: converting " + "to unstructured: " + err.Error())
	}
	return m
}

func stringMapToAny(in map[string]string) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
