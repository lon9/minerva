package kubeclient

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"k8s.io/client-go/rest"
)

// Environment variables that tune every Kubernetes client this package builds,
// on both the single-cluster path (New) and the multi-cluster Registry.
const (
	QPSEnvVar     = "PLATFORM_KUBE_QPS"
	BurstEnvVar   = "PLATFORM_KUBE_BURST"
	TimeoutEnvVar = "PLATFORM_KUBE_TIMEOUT"
)

// Limits bounds a client's request rate and the time one request may take.
// The values are applied to the rest.Config so no call can wait on an
// unresponsive apiserver without a deadline.
type Limits struct {
	QPS     float32
	Burst   int
	Timeout time.Duration
}

// DefaultLimits keeps client-go's own rate defaults but, unlike them, bounds
// every request. Raise them once the multi-cluster throughput is measured.
func DefaultLimits() Limits {
	return Limits{QPS: 20, Burst: 30, Timeout: 30 * time.Second}
}

// LimitsFromEnv reads the three variables, falling back to DefaultLimits for
// unset ones, and rejects values that would disable a bound.
func LimitsFromEnv(getenv func(string) string) (Limits, error) {
	l := DefaultLimits()
	if v := strings.TrimSpace(getenv(QPSEnvVar)); v != "" {
		f, err := strconv.ParseFloat(v, 32)
		if err != nil || f <= 0 {
			return Limits{}, fmt.Errorf("%s: want a positive number, got %q", QPSEnvVar, v)
		}
		l.QPS = float32(f)
	}
	if v := strings.TrimSpace(getenv(BurstEnvVar)); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return Limits{}, fmt.Errorf("%s: want a positive integer, got %q", BurstEnvVar, v)
		}
		l.Burst = n
	}
	if v := strings.TrimSpace(getenv(TimeoutEnvVar)); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return Limits{}, fmt.Errorf("%s: want a positive duration such as 30s, got %q", TimeoutEnvVar, v)
		}
		l.Timeout = d
	}
	if float32(l.Burst) < l.QPS {
		return Limits{}, fmt.Errorf("%s (%d) must not be below %s (%v)", BurstEnvVar, l.Burst, QPSEnvVar, l.QPS)
	}
	return l, nil
}

func (l Limits) apply(cfg *rest.Config) {
	cfg.QPS = l.QPS
	cfg.Burst = l.Burst
	cfg.Timeout = l.Timeout
}
