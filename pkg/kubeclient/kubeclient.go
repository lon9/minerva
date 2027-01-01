// Package kubeclient builds the controller-runtime client the *-admin
// services use to read and write the control plane's custom resources.
package kubeclient

import (
	"fmt"
	"os"

	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// NewScheme returns a scheme with the built-in Kubernetes types and the
// paas.v1alpha1 custom resources registered.
func NewScheme() (*runtime.Scheme, error) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return nil, err
	}
	if err := paasv1beta1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	return scheme, nil
}

// New connects to the cluster named by KUBECONFIG, or the in-cluster config.
// It routes controller-runtime's logger to slog.Default so the client does not dump a
// "log.SetLogger(...) was never called" stack trace on first use.
//
// Rate and timeout come from PLATFORM_KUBE_QPS / _BURST / _TIMEOUT (see Limits).
func New() (client.Client, error) {
	limits, err := LimitsFromEnv(os.Getenv)
	if err != nil {
		return nil, err
	}
	return newWithLimits(limits)
}

func newWithLimits(limits Limits) (client.Client, error) {
	ensureControllerRuntimeLogger()
	scheme, err := NewScheme()
	if err != nil {
		return nil, err
	}
	restConfig, err := ctrl.GetConfig()
	if err != nil {
		return nil, fmt.Errorf("load kubernetes config (set KUBECONFIG or run in-cluster): %w", err)
	}
	limits.apply(restConfig)
	c, err := client.New(restConfig, client.Options{Scheme: scheme})
	if err != nil {
		return nil, fmt.Errorf("create kubernetes client: %w", err)
	}
	return c, nil
}

// NewCache returns an informer cache over the same cluster and limits as New,
// for a reader that follows changes through a watch instead of re-listing. The
// caller starts it with Start and waits for WaitForCacheSync.
func NewCache() (cache.Cache, error) {
	limits, err := LimitsFromEnv(os.Getenv)
	if err != nil {
		return nil, err
	}
	ensureControllerRuntimeLogger()
	scheme, err := NewScheme()
	if err != nil {
		return nil, err
	}
	restConfig, err := ctrl.GetConfig()
	if err != nil {
		return nil, fmt.Errorf("load kubernetes config (set KUBECONFIG or run in-cluster): %w", err)
	}
	limits.apply(restConfig)
	c, err := cache.New(restConfig, cache.Options{Scheme: scheme})
	if err != nil {
		return nil, fmt.Errorf("create kubernetes cache: %w", err)
	}
	return c, nil
}
