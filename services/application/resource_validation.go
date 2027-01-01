package application

import (
	corev1 "k8s.io/api/core/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// validateResources rejects what the API server would reject when a workload is built: a non-positive
// quantity, or a limit below its request. Left in, the Application or Job would be stored and then
// never run.
func validateResources(r *paasv1beta1.ResourceSpec) error {
	if r == nil {
		return nil
	}
	for _, l := range []corev1.ResourceList{r.Requests, r.Limits} {
		for name, q := range l {
			if q.Sign() <= 0 {
				return invalidArgument("resources.%s must be positive", name)
			}
		}
	}
	for name, request := range r.Requests {
		if limit, ok := r.Limits[name]; ok && limit.Cmp(request) < 0 {
			return invalidArgument("resources.limits.%s must not be below the request", name)
		}
	}
	return nil
}
