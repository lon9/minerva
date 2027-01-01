// Package reconcileconc reads how many workers each controller runs (IMP-19, SCALE-003).
//
// controller-runtime runs one worker per controller unless told otherwise, so one slow
// reconcile holds up every object of that kind. The count is a deployment setting:
// RECONCILE_CONCURRENCY sets the default for a process and
// RECONCILE_CONCURRENCY_<CONTROLLER> overrides it for one controller.
package reconcileconc

import (
	"fmt"
	"strconv"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/controller"
)

const (
	// EnvVar is the process-wide default.
	EnvVar = "RECONCILE_CONCURRENCY"
	// MaxWorkers caps a value so a typo cannot turn into thousands of goroutines hitting the apiserver.
	MaxWorkers = 64
	// DefaultWorkers is controller-runtime's own default, kept so that nothing changes unless configured.
	DefaultWorkers = 1
)

// FromEnv returns the worker count for the named controller (for example "application" or
// "custom-domain"): the per-controller variable, else RECONCILE_CONCURRENCY, else 1.
func FromEnv(getenv func(string) string, controllerName string) (int, error) {
	perController := EnvVar + "_" + strings.ToUpper(strings.ReplaceAll(controllerName, "-", "_"))
	for _, name := range []string{perController, EnvVar} {
		v := strings.TrimSpace(getenv(name))
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxWorkers {
			return 0, fmt.Errorf("%s: want an integer from 1 to %d, got %q", name, MaxWorkers, v)
		}
		return n, nil
	}
	return DefaultWorkers, nil
}

// Options turns a worker count into controller options. A count of 0 (a reconciler built
// without configuration) leaves controller-runtime's default in place.
func Options(workers int) controller.Options {
	return controller.Options{MaxConcurrentReconciles: workers}
}
