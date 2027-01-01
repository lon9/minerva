package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// IsolationPolicies names the ValidatingAdmissionPolicies a workload cluster must enforce before
// the Orchestrator readies a tenant Environment (OPS-05, IMP-13). The workload-rbac chart installs
// them under these names and grants the Orchestrator `get` on exactly these; a chart test keeps the
// two lists in step.
var IsolationPolicies = []string{
	"require-gvisor-runtimeclass",
	"require-restricted-pod-security",
	"restrict-build-trigger",
	"confine-controller-writes",
	"confine-workspace-pods",
}

const (
	reasonIsolationMissing = "IsolationMissing"

	// isolationRecheckInterval is how long a passing check is trusted, and how soon a failing one is
	// retried. A policy deleted later is caught within one interval.
	isolationRecheckInterval = 30 * time.Second
)

// IsolationChecker verifies that the cluster enforces the tenant-isolation admission policies.
// There is deliberately no way to turn it off (ADR-0089): an Environment in a cluster without them
// would run tenant code outside gVisor and the restricted Pod Security rules, and nothing would
// show it.
type IsolationChecker struct {
	// Reader reads the policies. Production passes the manager's uncached API reader, so the check
	// needs only `get` and starts no informer.
	Reader client.Reader

	mu      sync.Mutex
	okUntil time.Time
	nowFunc func() time.Time
}

func (c *IsolationChecker) now() time.Time {
	if c.nowFunc != nil {
		return c.nowFunc()
	}
	return time.Now()
}

// Check returns nil when every isolation policy exists with a binding that denies. A passing result
// is cached for isolationRecheckInterval; a failing one never is.
func (c *IsolationChecker) Check(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.now().Before(c.okUntil) {
		return nil
	}
	for _, name := range IsolationPolicies {
		if err := c.checkOne(ctx, name); err != nil {
			c.okUntil = time.Time{}
			return err
		}
	}
	c.okUntil = c.now().Add(isolationRecheckInterval)
	return nil
}

func (c *IsolationChecker) checkOne(ctx context.Context, name string) error {
	var policy admissionregistrationv1.ValidatingAdmissionPolicy
	if err := c.Reader.Get(ctx, client.ObjectKey{Name: name}, &policy); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("ValidatingAdmissionPolicy %s is not installed (install the workload-rbac chart)", name)
		}
		return fmt.Errorf("read ValidatingAdmissionPolicy %s: %w", name, err)
	}
	if policy.Spec.FailurePolicy != nil && *policy.Spec.FailurePolicy == admissionregistrationv1.Ignore {
		return fmt.Errorf("ValidatingAdmissionPolicy %s has failurePolicy Ignore; it must fail closed", name)
	}
	var binding admissionregistrationv1.ValidatingAdmissionPolicyBinding
	if err := c.Reader.Get(ctx, client.ObjectKey{Name: name}, &binding); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("ValidatingAdmissionPolicyBinding %s is not installed, so the policy enforces nothing", name)
		}
		return fmt.Errorf("read ValidatingAdmissionPolicyBinding %s: %w", name, err)
	}
	if binding.Spec.PolicyName != name {
		return fmt.Errorf("ValidatingAdmissionPolicyBinding %s binds policy %q, not %q", name, binding.Spec.PolicyName, name)
	}
	if !slices.Contains(binding.Spec.ValidationActions, admissionregistrationv1.Deny) {
		return fmt.Errorf("ValidatingAdmissionPolicyBinding %s does not deny (validationActions %v)", name, binding.Spec.ValidationActions)
	}
	return nil
}

// CheckAPIServerExcluded refuses a kube-apiserver address that a tenant Pod's internet egress rule
// would reach (SEC-018). The rule allows the whole internet except builtinDenyCIDRs and the
// configured EgressDenyCIDRs, so an apiserver with a public address must be listed in
// PLATFORM_EGRESS_DENY_CIDRS or the Pods can dial it. Only an IP literal can be judged: a hostname
// is not resolved here, and loopback is a kubeconfig of a host-run development process.
func CheckAPIServerExcluded(host string, configured []string) error {
	if host == "" {
		return errors.New("kube-apiserver address is empty")
	}
	authority := host
	if u, err := url.Parse(host); err == nil && u.Host != "" {
		authority = u.Host
	}
	hostname := authority
	if h, _, err := net.SplitHostPort(authority); err == nil {
		hostname = h
	}
	addr, err := netip.ParseAddr(strings.Trim(hostname, "[]"))
	if err != nil || addr.IsLoopback() || addr.IsUnspecified() {
		return nil
	}
	for _, cidr := range append(append([]string{}, builtinDenyCIDRs...), configured...) {
		if prefix, err := netip.ParsePrefix(cidr); err == nil && prefix.Contains(addr) {
			return nil
		}
	}
	return fmt.Errorf("kube-apiserver address %s is outside every egress deny range, so tenant Pods can dial it: add its range to PLATFORM_EGRESS_DENY_CIDRS", addr)
}
