package verify

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"k8s.io/client-go/kubernetes"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// Deps are the ways to look at the installation.
type Deps struct {
	// ListClusters reads the registry with the operator's credential.
	ListClusters func(ctx context.Context) ([]*projectv1.ClusterInfo, error)
	Platform     func() (kubernetes.Interface, error)
	// Target connects to the cluster being verified.
	Target func() (Target, error)
	// PlatformUsernameOfToken asks the Platform's apiserver who token is, with
	// no other credential.
	PlatformUsernameOfToken func(ctx context.Context, token string) (string, error)
	// UsernameAt asks the apiserver at apiServerURL, verified by caData, who
	// token is, with no other credential.
	UsernameAt func(ctx context.Context, apiServerURL, caData, token string) (string, error)
	// Reachability reads what the Platform's services report about a cluster.
	Reachability func(platform kubernetes.Interface, clusterID string) func(context.Context) (Reachability, error)
	// Entrance connects to https://host/ from this machine and returns the
	// answer's status (HTTPSEntrance).
	Entrance func(ctx context.Context, host string) (string, error)
	// ClusterTokenTrust asks IAM which registered cluster's token this is.
	ClusterTokenTrust func(ctx context.Context, token string) (*iamv1.CheckClusterTokenTrustResponse, error)
}

// Options bound the wait for what lags, such as a metric.
type Options struct {
	Wait     time.Duration
	Interval time.Duration
	// AudiencePrefix is the charts' kubeClusters.tokenAudiencePrefix.
	AudiencePrefix string
	// ProbeImage is the cluster-verify-probe image that test Pods run. Without
	// it, verify creates nothing in the cluster and skips what needs Pods.
	ProbeImage string
}

// Result is the outcome of one run.
type Result struct {
	Checks preflight.Report
	// Fingerprint is the registry's connection_fingerprint as read before the
	// checks, which a pass is recorded with.
	Fingerprint string
}

// Err is nil only when every check ran and passed: a recorded pass lets the
// cluster become ACTIVE (ADR-0147 section 4).
func (r Result) Err() error {
	var failed, skipped []string
	for _, c := range r.Checks {
		switch c.Status {
		case preflight.StatusPass:
		case preflight.StatusSkip:
			skipped = append(skipped, c.Name)
		default:
			failed = append(failed, c.Name)
		}
	}
	switch {
	case len(r.Checks) == 0:
		return errors.New("verify: no check ran")
	case len(failed) > 0:
		return fmt.Errorf("verify: %d check(s) failed, so nothing was recorded: %s", len(failed), strings.Join(failed, ", "))
	case len(skipped) > 0:
		return fmt.Errorf("verify: the acceptance check is incomplete, so nothing was recorded; not checked: %s",
			strings.Join(skipped, ", "))
	}
	return nil
}

// Record records the pass of a run with record, unless the run was no pass. The
// Platform refuses a fingerprint that is no longer the cluster's.
func Record(ctx context.Context, clusterID string, result Result,
	record func(ctx context.Context, clusterID, fingerprint string) error) error {
	if err := result.Err(); err != nil {
		return err
	}
	if result.Fingerprint == "" {
		return errors.New("verify: every check passed, but the registry gave no connection fingerprint, so nothing was recorded")
	}
	if err := record(ctx, clusterID, result.Fingerprint); err != nil {
		return fmt.Errorf("verify: every check passed, but the pass was not recorded: %w", err)
	}
	return nil
}

// Run checks a joined cluster. It records nothing. In the cluster's apiserver
// it stores an object only with Options.ProbeImage: test Environments and their
// Pods, which it removes before it returns (LabelVerifyRun). With or without it,
// it sends a test alert to the cluster's Alertmanager.
func Run(ctx context.Context, cfg clusterconfig.Config, opts Options, deps Deps) Result {
	registration, info, registered := checkRegistration(ctx, cfg, deps)
	recognition := preflight.Check{Name: "platform.recognition", Status: preflight.StatusFail,
		Detail: "not checked: the cluster is not registered as configured"}
	if registration.Status == preflight.StatusPass {
		recognition = checkRecognition(ctx, cfg.ID, opts, deps)
	}
	checks := preflight.Report{registration}
	composition, target := checkComposition(ctx, cfg, info, opts, deps)
	checks = append(checks, composition...)
	run := startTestRun(ctx, target, opts)
	checks = append(checks, checkIsolation(ctx, target, opts, run))
	checks = append(checks, checkToPlatform(ctx, cfg.Platform, target, opts, run)...)
	checks = append(checks, checkEndToEnd(ctx, target, opts, run))
	checks = append(checks, checkVolume(ctx, target, opts, run))
	checks = append(checks, checkEntrance(ctx, cfg.ID, cfg.Domain, opts, run, deps))
	checks = append(checks, checkMonitoring(ctx, cfg.ID, target, opts, run))
	checks = append(checks, recognition, checkAudience(ctx, cfg, target, registered, opts, deps))
	checks = append(checks, checkTrust(ctx, cfg.ID, target, opts, deps))
	return Result{Checks: checks, Fingerprint: info.GetConnectionFingerprint()}
}

// checkRegistration is how project-admin recognises the cluster. It returns the
// registration when it is as configured, and every registered cluster.
func checkRegistration(ctx context.Context, cfg clusterconfig.Config,
	deps Deps) (preflight.Check, *projectv1.ClusterInfo, []*projectv1.ClusterInfo) {
	check := preflight.Check{Name: "registration", Status: preflight.StatusFail}
	clusters, err := deps.ListClusters(ctx)
	if err != nil {
		check.Detail = fmt.Sprintf("list the registered clusters: %v", err)
		return check, nil, nil
	}
	i := slices.IndexFunc(clusters, func(c *projectv1.ClusterInfo) bool { return c.GetClusterId() == cfg.ID })
	switch {
	case i < 0:
		check.Detail = fmt.Sprintf("%s is not registered", cfg.ID)
	case clusters[i].GetArch() != cfg.Arch:
		check.Detail = fmt.Sprintf("%s is registered as %s, but the config file says %s", cfg.ID, clusters[i].GetArch(), cfg.Arch)
	default:
		check.Status = preflight.StatusPass
		check.Detail = fmt.Sprintf("%s is registered as %s", cfg.ID, cfg.Arch)
		return check, clusters[i], clusters
	}
	return check, nil, clusters
}

func checkRecognition(ctx context.Context, clusterID string, opts Options, deps Deps) preflight.Check {
	check := preflight.Check{Name: "platform.recognition", Status: preflight.StatusFail}
	platform, err := deps.Platform()
	if err != nil {
		check.Detail = fmt.Sprintf("connect to the Platform cluster: %v", err)
		return check
	}
	waiting, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	read := deps.Reachability(platform, clusterID)
	err = WaitFor(waiting, opts.Interval, func(ctx context.Context) error {
		return CheckRecognition(ctx, platform, read)
	})
	if err != nil {
		// One line per service, in a table cell.
		check.Detail = strings.ReplaceAll(err.Error(), "\n", "; ")
		return check
	}
	check.Status = preflight.StatusPass
	check.Detail = fmt.Sprintf("every replica of the %d services reaches the cluster", len(Services))
	return check
}
