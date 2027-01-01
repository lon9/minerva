package verify_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

var quick = verify.Options{Wait: 50 * time.Millisecond, Interval: 5 * time.Millisecond}

func deps(in *installation, registered ...*projectv1.ClusterInfo) verify.Deps {
	return verify.Deps{
		ListClusters:      func(context.Context) ([]*projectv1.ClusterInfo, error) { return registered, nil },
		Platform:          func() (kubernetes.Interface, error) { return in.kube(), nil },
		Target:            joined().target,
		Entrance:          func(context.Context, string) (string, error) { return "HTTP 404", nil },
		ClusterTokenTrust: trusted,
		Reachability: func(kubernetes.Interface, string) func(context.Context) (verify.Reachability, error) {
			return func(context.Context) (verify.Reachability, error) { return in.reachable, nil }
		},
	}
}

var (
	w3       = w3Existing
	w3Joined = &projectv1.ClusterInfo{ClusterId: "w3", Arch: "amd64", OidcIssuer: w3Issuer}
)

func status(t *testing.T, report preflight.Report, name string) preflight.Check {
	t.Helper()
	for _, c := range report {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no check %q in %+v", name, report)
	return preflight.Check{}
}

// A pass that is recorded lets the cluster become ACTIVE, so a run in which
// nothing failed but something was left out must still not look like a pass
// (ADR-0147 section 4). Without a probe image, what needs Pods is left out.
func TestRun_IsNotAPassWithoutAProbeImage(t *testing.T) {
	result := newIdentity(t).run()

	for _, name := range append([]string{"registration", "platform.recognition", "identity.audience", "monitoring",
		"storage-ingress.entrance"}, compositionChecks...) {
		if c := status(t, result.Checks, name); c.Status != preflight.StatusPass {
			t.Errorf("%s = %+v", name, c)
		}
	}
	for _, name := range []string{"isolation", "storage-ingress.volume", "to-platform.system", "to-platform.tenant",
		"end-to-end"} {
		if c := status(t, result.Checks, name); c.Status != preflight.StatusSkip {
			t.Errorf("%s = %+v, want it shown as not checked", name, c)
		}
	}
	if err := result.Err(); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Errorf("Err = %v, want it to say the check is incomplete", err)
	}
}

func TestRun_NamesTheServiceThatDoesNotReachTheCluster(t *testing.T) {
	in := healthy()
	in.reachable[appPod] = false

	result := verify.Run(context.Background(), w3, quick, deps(in, w3Joined))

	c := status(t, result.Checks, "platform.recognition")
	if c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "application-admin-a cannot reach") {
		t.Errorf("recognition = %+v", c)
	}
	if err := result.Err(); err == nil || !strings.Contains(err.Error(), "platform.recognition") {
		t.Errorf("Err = %v", err)
	}
}

// The metric lags, so one failed reading is not the verdict.
func TestRun_WaitsForTheMetric(t *testing.T) {
	in := healthy()
	d := deps(in, w3Joined)
	reads := 0
	d.Reachability = func(kubernetes.Interface, string) func(context.Context) (verify.Reachability, error) {
		return func(context.Context) (verify.Reachability, error) {
			if reads++; reads < 3 {
				return verify.Reachability{}, nil
			}
			return in.reachable, nil
		}
	}

	result := verify.Run(context.Background(), w3, verify.Options{Wait: 5 * time.Second, Interval: time.Millisecond}, d)

	if c := status(t, result.Checks, "platform.recognition"); c.Status != preflight.StatusPass || reads != 3 {
		t.Errorf("recognition = %+v after %d reads", c, reads)
	}
}

// project-admin recognises a cluster by registering it; without that there is nothing to wait for.
func TestRun_ChecksTheRegistration(t *testing.T) {
	for name, tc := range map[string]struct {
		deps verify.Deps
		want string
	}{
		"not registered": {deps(healthy()), "not registered"},
		"another arch":   {deps(healthy(), &projectv1.ClusterInfo{ClusterId: "w3", Arch: "arm64"}), "arm64"},
		"registry unavailable": {verify.Deps{ListClusters: func(context.Context) ([]*projectv1.ClusterInfo, error) {
			return nil, errors.New("connection refused")
		}, Entrance: deps(healthy()).Entrance, ClusterTokenTrust: trusted}, "connection refused"},
	} {
		t.Run(name, func(t *testing.T) {
			result := verify.Run(context.Background(), w3, quick, tc.deps)

			c := status(t, result.Checks, "registration")
			if c.Status != preflight.StatusFail || !strings.Contains(c.Detail, tc.want) {
				t.Errorf("registration = %+v", c)
			}
			if c := status(t, result.Checks, "platform.recognition"); c.Status != preflight.StatusFail {
				t.Errorf("recognition = %+v", c)
			}
		})
	}
}

func TestRun_ReportsAPlatformItCannotConnectTo(t *testing.T) {
	d := deps(healthy(), w3Joined)
	d.Platform = func() (kubernetes.Interface, error) { return nil, errors.New("bad kubeconfig") }

	result := verify.Run(context.Background(), w3, quick, d)

	if c := status(t, result.Checks, "platform.recognition"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "bad kubeconfig") {
		t.Errorf("recognition = %+v", c)
	}
}

// A reading that the deadline cuts short says nothing about the cluster. The failure to report is
// the last one seen while there was still time.
func TestWaitFor_KeepsTheFailureFromBeforeTheDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	real := errors.New("application-admin-a cannot reach the cluster")
	calls := 0

	err := verify.WaitFor(ctx, time.Millisecond, func(ctx context.Context) error {
		if calls++; calls == 1 {
			return real
		}
		cancel()
		return ctx.Err()
	})

	if !errors.Is(err, real) || !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the real failure and the reason the wait ended", err)
	}
}
