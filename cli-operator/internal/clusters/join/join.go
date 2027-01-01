// Package join connects a workload cluster to the installation, from the
// operator's side (ADR-0147, design docs/design/cluster-autoscaling-design.md
// 6.3). Every step applies the same thing again without harm, so that a run
// that stopped is finished by running it again, from any machine.
package join

import (
	"context"
	"fmt"
	"io"
	"net/netip"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// Objects reads and writes the objects of one Kubernetes cluster.
type Objects interface {
	// Apply applies obj server-side as manager, taking over the fields it
	// names.
	Apply(ctx context.Context, manager string, obj *unstructured.Unstructured) error
	// Create creates obj, and leaves one that exists alone.
	Create(ctx context.Context, obj *unstructured.Unstructured) (created bool, err error)
	Get(ctx context.Context, apiVersion, kind, namespace, name string) (*unstructured.Unstructured, error)
}

// Cluster is the Platform's cluster or the one being joined.
type Cluster interface {
	Objects
	// Endpoint is the URL of the apiserver as the operator's kubeconfig has
	// it.
	Endpoint() string
	// CAData is the PEM the kubeconfig trusts the apiserver by.
	CAData() (string, error)
	// Issuer is the cluster's ServiceAccount token issuer.
	Issuer(ctx context.Context) (string, error)
	List(ctx context.Context, apiVersion, kind, namespace string) ([]*unstructured.Unstructured, error)
	// Delete deletes the object; one that is not there is deleted already.
	Delete(ctx context.Context, apiVersion, kind, namespace, name string) error
}

// Command is an external command join runs.
type Command struct {
	Name string
	Args []string
	// Env is added to the command's environment.
	Env   map[string]string
	Stdin io.Reader
}

// Deps are the ways to look at and to change the world.
type Deps struct {
	// ListClusters reads the registry with the operator's credential.
	ListClusters func(ctx context.Context) ([]*projectv1.ClusterInfo, error)
	// Preflight checks that the cluster is ready to be joined.
	Preflight func(ctx context.Context) preflight.Report
	Platform  func() (Cluster, error)
	Target    func() (Cluster, error)
	// Connect reaches a cluster joined before with its own kubeconfig.
	Connect func(kubeconfig string) (Cluster, error)
	Run     func(ctx context.Context, command Command) error
	// AwaitConnections returns nil once every ready replica of the services
	// holds exactly the kubeconfigs in want (cluster ID to the fingerprint of
	// its file). The services re-read them while they run, so nothing restarts
	// for a change of them. It is polled until it passes or the wait ends.
	AwaitConnections func(ctx context.Context, services []verify.Service, want map[string]string) error
	// Output runs a command and returns its standard output. Its error holds
	// what the command wrote to standard error.
	Output func(ctx context.Context, command Command) ([]byte, error)
	IAM    func(ctx context.Context) (IAM, io.Closer, error)
	// SSH reaches the nodes of a k3s cluster.
	SSH NodeShell
	// Trust says whether the cluster accepts a Platform token for its own
	// audience, which join configures for a k3s cluster.
	Trust func(ctx context.Context) (string, error)
	// Fetch reads an upstream manifest.
	Fetch func(ctx context.Context, url string) ([]byte, error)
	// Confirm asks the operator whether the network is open. nil if there is
	// nobody to ask.
	Confirm func(ctx context.Context) (bool, error)
	// Log is told the progress, and what the operator must do. No secret
	// reaches it from join itself.
	Log io.Writer
}

// Options are what a run needs beyond the cluster config file.
type Options struct {
	// RepoDir is a checkout of this repository: the charts, the helmfile and
	// the manifests join applies.
	RepoDir string
	// DefaultRunsWorkloads is needed until the values directory has the
	// Platform's file.
	DefaultRunsWorkloads *bool
	// AudiencePrefix is the charts' kubeClusters.tokenAudiencePrefix.
	AudiencePrefix string
	// ReservedIDs are the IDs of clusters not joined yet, whose tokens the
	// Pods get ahead of their join.
	ReservedIDs []string
	// Connected is what the config files of the clusters joined before say of
	// them; the join updates their orchestrators.
	Connected []clusterconfig.Connected
	// NetworkAdmitted says that the network is already open, with
	// networkAdmission.mode manual.
	NetworkAdmitted bool
	// PollInterval and WaitTimeout bound the waits for objects to become
	// ready. 0 takes the default.
	PollInterval, WaitTimeout time.Duration
}

const (
	defaultPollInterval = 5 * time.Second
	// defaultWaitTimeout covers a DNS-01 challenge.
	defaultWaitTimeout = 10 * time.Minute
)

// Result is the outcome of one run: the guards, then the steps.
type Result struct {
	Checks preflight.Report
}

// Err is nil only when the cluster is joined.
func (r Result) Err() error {
	var failed, skipped []string
	for _, c := range r.Checks {
		switch c.Status {
		case preflight.StatusFail:
			failed = append(failed, c.Name)
		case preflight.StatusSkip:
			skipped = append(skipped, c.Name)
		}
	}
	switch {
	case len(failed) > 0:
		return fmt.Errorf("join: failed: %s", strings.Join(failed, ", "))
	case len(skipped) > 0:
		return fmt.Errorf("join: incomplete, the cluster is not joined: %s", strings.Join(skipped, ", "))
	}
	return nil
}

// run holds what the guards learned and the steps use.
type run struct {
	cfg  clusterconfig.Config
	opts Options
	deps Deps

	secrets  resolvedSecrets
	plan     clustervalues.JoinPlan
	platform Cluster
	target   Cluster
	// platformAPI and targetAPI are the two apiservers.
	platformAPI, targetAPI hostPort
	// connected are the orchestrators of the clusters joined before, once
	// guard.connected-clusters has checked them.
	connected        []orchestratorOf
	connectedChecked bool
	// orchestrators are those the join updates: the connected ones, and that
	// of "default" where it runs workloads.
	orchestrators []orchestratorOf
	// providerBytes is the program of credentialProviderFile, read once.
	providerBytes []byte
	// removing is the cluster Remove takes out, "" in a join: its connection
	// alone may leave the Platform.
	removing string
	// lifted are the addresses of the cluster Remove takes out, whose limits
	// alone an orchestrator may lose. A join lifts none.
	lifted []netip.Prefix
	// nats is the dedicated NATS cluster once guard.tenant-nats has checked
	// it, nil where the Platform serves the Tenant NATS.
	nats *natsTarget
}

// step is one step of design 6.3.
type step struct {
	name string
	what string
	run  func(ctx context.Context) (string, error)
}

func (r *run) steps() []step {
	return []step{
		{"prerequisites", "what the cluster needs before its helmfile", r.prerequisites},
		{"trust", "the apiserver trusts the Platform for its own audience; the nodes of a k3s cluster are configured", r.trust},
		{"network", "the network is open between the Platform and the cluster", r.network},
		{"tenant-nats", "a dedicated Tenant NATS cluster admits the cluster's nodes", r.applyNATS},
		{"mtls", "the client certificate and the Platform's server CA are delivered", r.mtls},
		{"components", "the components are installed with helmfile", r.components},
		{"platform", "register the cluster as STANDBY and add its connection to the Platform", r.register},
		{"trusted-services", "register the cluster's trusted ServiceAccounts and Hydra clients (a human operator)", r.trustedServices},
		{"cache-sync", "create the cluster's pull-through cache account and add it to the registry group (a human operator)", r.cacheSync},
		{"components-again", "apply the helmfile again with the new client ids", r.componentsAgain},
		{"existing-clusters", "update the egress limits of the clusters joined before", r.updateOthers},
	}
}

// Run joins the cluster. It changes nothing unless every guard passes, and
// stops at the first step that fails.
func Run(ctx context.Context, cfg clusterconfig.Config, opts Options, deps Deps) Result {
	if opts.PollInterval == 0 {
		opts.PollInterval = defaultPollInterval
	}
	if opts.WaitTimeout == 0 {
		opts.WaitTimeout = defaultWaitTimeout
	}
	r := &run{cfg: cfg, opts: opts, deps: deps}
	checks, ready := r.guards(ctx)
	for _, s := range r.steps() {
		switch {
		case !ready:
			checks = append(checks, preflight.Check{Name: s.name, Status: preflight.StatusSkip, Detail: "not run"})
		default:
			r.logf("==> %s: %s", s.name, s.what)
			check := outcome(s.name)(s.run(ctx))
			checks = append(checks, check)
			ready = check.Status == preflight.StatusPass
		}
	}
	return Result{Checks: checks}
}

// outcome turns what a guard or a step returned into its row.
func outcome(name string) func(detail string, err error) preflight.Check {
	return func(detail string, err error) preflight.Check {
		if err != nil {
			// One line, in a table cell.
			return preflight.Check{Name: name, Status: preflight.StatusFail, Detail: strings.ReplaceAll(err.Error(), "\n", "; ")}
		}
		return preflight.Check{Name: name, Status: preflight.StatusPass, Detail: detail}
	}
}

func (r *run) logf(format string, args ...any) {
	fmt.Fprintf(r.deps.Log, format+"\n", args...)
}
