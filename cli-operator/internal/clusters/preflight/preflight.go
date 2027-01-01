// Package preflight checks, without changing anything, that a workload cluster
// or its machines are ready to be joined (ADR-0147 section 2, design
// docs/design/cluster-autoscaling-design.md 6.4).
package preflight

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"k8s.io/client-go/kubernetes"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// Status is the outcome of one check.
type Status string

const (
	StatusPass Status = "PASS"
	StatusFail Status = "FAIL"
	// StatusSkip marks what a later step checks, because seeing it needs a
	// change to the cluster.
	StatusSkip Status = "SKIP"
)

// Check is one prerequisite and what was seen.
type Check struct {
	Name   string `json:"name" yaml:"name"`
	Status Status `json:"status" yaml:"status"`
	Detail string `json:"detail" yaml:"detail"`
}

// Report is every check of one run, in the order they ran.
type Report []Check

// Err names the failed checks, or is nil.
func (r Report) Err() error {
	var failed []string
	for _, c := range r {
		if c.Status == StatusFail {
			failed = append(failed, c.Name)
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return fmt.Errorf("preflight: %d check(s) failed: %s", len(failed), strings.Join(failed, ", "))
}

// Cluster is read access to one Kubernetes cluster.
type Cluster interface {
	Kube() kubernetes.Interface
	// Issuer is the cluster's ServiceAccount token issuer.
	Issuer(ctx context.Context) (string, error)
}

// TargetCluster is the cluster to be joined.
type TargetCluster interface {
	Cluster
	// UsernameOfToken asks the cluster who it takes the bearer of token to be,
	// sending no other credential.
	UsernameOfToken(ctx context.Context, token string) (string, error)
	// AnonymousJWKS reads the keys of the cluster's tokens without any
	// credential, and returns how many there are.
	AnonymousJWKS(ctx context.Context) (int, error)
}

// SSHRunner runs one command on a machine.
type SSHRunner interface {
	Run(ctx context.Context, node clusterconfig.Node, command string) (string, error)
}

// Resolver is the part of *net.Resolver the DNS check needs.
type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// Deps are the ways to look at the world. Platform and Target are called only
// when a check needs them, so that a failure to connect is one failed check and
// not the end of the run.
type Deps struct {
	// ListClusters reads the registry with the operator's credential.
	ListClusters func(ctx context.Context) ([]*projectv1.ClusterInfo, error)
	Platform     func() (Cluster, error)
	Target       func() (TargetCluster, error)
	SSH          SSHRunner
	DNS          Resolver
	LookPath     func(name string) (string, error)
}

// Options are what the run needs beyond the cluster config file.
type Options struct {
	// AudiencePrefix is the charts' kubeClusters.tokenAudiencePrefix. The new
	// cluster must trust <prefix>-<id> (ADR-0147 section 5).
	AudiencePrefix string
}

// checkTimeout bounds one check, so that an address that does not answer
// delays the report instead of hanging it.
const checkTimeout = 20 * time.Second

// requiredTools are what join runs on the operator's side; sshTool is for the
// nodes of a k3s cluster.
var requiredTools = []string{"helm", "helmfile"}

const sshTool = "ssh"

// Run makes every check that applies to the config and returns all results.
func Run(ctx context.Context, cfg clusterconfig.Config, opts Options, deps Deps) Report {
	r := &runner{ctx: ctx, cfg: cfg, opts: opts, deps: deps}
	r.tools()
	r.platformRegistry()
	r.platformKubernetes()
	r.registration()
	r.dns()
	if cfg.Distribution == clusterconfig.DistributionK3s {
		r.machines()
	}
	r.cluster()
	r.report = append(r.report, Check{Name: "later", Status: StatusSkip, Detail: "network between the Platform and the cluster, " +
		"image and tenant image pulls, public ingress, certificates and alert delivery need changes to see: join and verify check them"})
	return r.report
}

// runner collects the results of one run, and keeps what later checks reuse.
type runner struct {
	ctx    context.Context
	cfg    clusterconfig.Config
	opts   Options
	deps   Deps
	report Report

	registered     []*projectv1.ClusterInfo
	registryErr    error
	platform       Cluster
	platformErr    error
	platformIssuer string
}

// check runs one check under its own deadline. fn returns what it saw.
func (r *runner) check(name string, fn func(ctx context.Context) (string, error)) {
	ctx, cancel := context.WithTimeout(r.ctx, checkTimeout)
	defer cancel()
	detail, err := fn(ctx)
	if err != nil {
		r.report = append(r.report, Check{Name: name, Status: StatusFail, Detail: err.Error()})
		return
	}
	r.report = append(r.report, Check{Name: name, Status: StatusPass, Detail: detail})
}

func (r *runner) tools() {
	r.check("tools", func(context.Context) (string, error) {
		tools := requiredTools
		if r.cfg.Distribution == clusterconfig.DistributionK3s {
			tools = append(slices.Clone(tools), sshTool)
		}
		var problems []error
		for _, name := range tools {
			if _, err := r.deps.LookPath(name); err != nil {
				problems = append(problems, fmt.Errorf("%s: %w", name, err))
			}
		}
		return strings.Join(tools, ", ") + " found", errors.Join(problems...)
	})
}

func (r *runner) platformRegistry() {
	r.check("platform.registry", func(ctx context.Context) (string, error) {
		r.registered, r.registryErr = r.deps.ListClusters(ctx)
		if r.registryErr != nil {
			return "", fmt.Errorf("list clusters: %w", r.registryErr)
		}
		return fmt.Sprintf("the operator credential lists %d cluster(s)", len(r.registered)), nil
	})
}

func (r *runner) platformKubernetes() {
	r.check("platform.kubernetes", func(ctx context.Context) (string, error) {
		r.platform, r.platformErr = r.deps.Platform()
		if r.platformErr != nil {
			return "", r.platformErr
		}
		// Reading the issuer proves that the apiserver answers the operator,
		// and gives the checks of the new cluster what to compare.
		r.platformIssuer, r.platformErr = r.platform.Issuer(ctx)
		if r.platformErr != nil {
			return "", fmt.Errorf("read the Platform issuer: %w", r.platformErr)
		}
		return "issuer " + r.platformIssuer, nil
	})
}

// registration passes for an unregistered ID and for a rerun on a registered
// one, but not when the ID belongs to a cluster of another architecture.
func (r *runner) registration() {
	r.check("registration", func(context.Context) (string, error) {
		if r.registryErr != nil {
			return "", errors.New("not checked: the registry could not be read")
		}
		for _, c := range r.registered {
			if c.GetClusterId() != r.cfg.ID {
				continue
			}
			if c.GetArch() != r.cfg.Arch {
				return "", fmt.Errorf("cluster %s is registered as %s, not %s: a cluster keeps its architecture, use another id",
					r.cfg.ID, c.GetArch(), r.cfg.Arch)
			}
			return "already registered, state " + c.GetState(), nil
		}
		return "not registered yet", nil
	})
}

func (r *runner) dns() {
	r.check("dns", func(ctx context.Context) (string, error) {
		// Any name under the wildcard answers, so this one needs no record.
		host := fmt.Sprintf("minerva-preflight.%s.apps.%s", r.cfg.ID, r.cfg.Domain)
		addrs, err := r.deps.DNS.LookupHost(ctx, host)
		if err != nil {
			return "", fmt.Errorf("the wildcard *.%s.apps.%s must resolve: %w", r.cfg.ID, r.cfg.Domain, err)
		}
		return fmt.Sprintf("%s resolves to %s", host, strings.Join(addrs, ", ")), nil
	})
}
