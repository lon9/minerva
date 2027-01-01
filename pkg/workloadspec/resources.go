package workloadspec

import (
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// ErrInvalidQuantity marks a CPU or memory string that is not a Kubernetes
// quantity. It is the caller's mistake, so services map it to INVALID_ARGUMENT.
var ErrInvalidQuantity = errors.New("workloadspec: invalid resource quantity")

// ResourcesToProto renders a ResourceSpec for the API; nil stays nil.
func ResourcesToProto(r *paasv1beta1.ResourceSpec) *applicationv1.ResourceRequirements {
	if r == nil {
		return nil
	}
	return &applicationv1.ResourceRequirements{Requests: quantitiesToProto(r.Requests), Limits: quantitiesToProto(r.Limits)}
}

func quantitiesToProto(l corev1.ResourceList) *applicationv1.ResourceQuantities {
	if len(l) == 0 {
		return nil
	}
	cpu, memory := l[corev1.ResourceCPU], l[corev1.ResourceMemory]
	return &applicationv1.ResourceQuantities{Cpu: nonZeroString(cpu), Memory: nonZeroString(memory)}
}

func nonZeroString(q resource.Quantity) string {
	if q.IsZero() {
		return ""
	}
	return q.String()
}

// ResourcesFromProto parses Kubernetes quantity strings; a malformed one is
// reported as ErrInvalidQuantity naming the field. nil stays nil.
func ResourcesFromProto(r *applicationv1.ResourceRequirements) (*paasv1beta1.ResourceSpec, error) {
	if r == nil {
		return nil, nil
	}
	requests, err := quantitiesFromProto("resources.requests", r.GetRequests())
	if err != nil {
		return nil, err
	}
	limits, err := quantitiesFromProto("resources.limits", r.GetLimits())
	if err != nil {
		return nil, err
	}
	return &paasv1beta1.ResourceSpec{Requests: requests, Limits: limits}, nil
}

func quantitiesFromProto(field string, q *applicationv1.ResourceQuantities) (corev1.ResourceList, error) {
	if q == nil {
		return nil, nil
	}
	out := corev1.ResourceList{}
	for name, raw := range map[corev1.ResourceName]string{corev1.ResourceCPU: q.GetCpu(), corev1.ResourceMemory: q.GetMemory()} {
		if raw == "" {
			continue
		}
		parsed, err := resource.ParseQuantity(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: %s.%s %q", ErrInvalidQuantity, field, name, raw)
		}
		out[name] = parsed
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}
