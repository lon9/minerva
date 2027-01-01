package verify

import (
	"context"
	"errors"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apiextensionsclient "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// Target is the cluster being verified, reached with the kubeconfig of its
// config file.
type Target struct {
	Kube       kubernetes.Interface
	Extensions apiextensionsclient.Interface
	// Resources reads and writes the cluster's paas.dev objects.
	Resources client.Client
	// Issuer is the cluster's ServiceAccount token issuer.
	Issuer func(ctx context.Context) (string, error)
	// UsernameOfToken asks the cluster who token is, with no other credential.
	UsernameOfToken func(ctx context.Context, token string) (string, error)
	// Alertmanager sends a request to the cluster's Alertmanager.
	Alertmanager AlertmanagerAPI
}

// Kind is the kind of a component's workload.
type Kind string

const (
	KindDeployment Kind = "Deployment"
	KindDaemonSet  Kind = "DaemonSet"
)

// Component is a workload a joined cluster runs.
type Component struct {
	// Release is the release of the workload helmfile that installs it, empty
	// for what join installs itself.
	Release   string
	Namespace string
	Kind      Kind
	Name      string
}

// Components are what join leaves running in a workload cluster. A test keeps
// them in step with deploy/dev/cluster/stack-values/releases-workload.tsv. The
// function release runs the dispatcher alone here: function-admin is the
// Platform's (ADR-0110).
var Components = []Component{
	{"", "cert-manager", KindDeployment, "cert-manager"},
	{"", "cert-manager", KindDeployment, "cert-manager-cainjector"},
	{"", "cert-manager", KindDeployment, "cert-manager-webhook"},
	{"", "knative-serving", KindDeployment, "activator"},
	{"", "knative-serving", KindDeployment, "autoscaler"},
	{"", "knative-serving", KindDeployment, "controller"},
	{"", "knative-serving", KindDeployment, "webhook"},
	{"cloudnative-pg", "cnpg-system", KindDeployment, "cloudnative-pg"},
	{"plugin-barman-cloud", "cnpg-system", KindDeployment, "plugin-barman-cloud"},
	{"iam-nodeagent", "iam", KindDaemonSet, "iam-nodeagent"},
	{"traefik", "traefik", KindDeployment, "traefik"},
	{"kube-state-metrics", "kube-system", KindDeployment, "kube-state-metrics"},
	{"prometheus", "monitoring", KindDeployment, "alertmanager"},
	{"prometheus", "monitoring", KindDeployment, "prometheus"},
	{"flagger", "flagger-system", KindDeployment, "flagger"},
	{"victorialogs", "monitoring", KindDeployment, "victorialogs"},
	{"log-collector", "monitoring", KindDaemonSet, "log-collector"},
	{"workload-auth", "paas-system", KindDeployment, "workload-auth"},
	{"orchestrator", "paas-system", KindDeployment, "orchestrator"},
	{"build-controller", "build", KindDeployment, "build-controller"},
	{"database-backup-credentials", "database", KindDeployment, "database-backup-credentials"},
	{"function", "function", KindDeployment, "function-trigger-dispatcher"},
	{"routing-controller", "routing", KindDeployment, "routing-controller"},
}

// RequiredCRDs are the custom resources the platform uses in a workload
// cluster: all of paas.dev, and the others that the workload-rbac chart grants
// rights on (tests keep both). Cilium's is what tenant isolation needs.
var RequiredCRDs = []string{
	"applications.paas.dev",
	"buckets.paas.dev",
	"builds.paas.dev",
	"configrevisions.paas.dev",
	"customdomains.paas.dev",
	"databases.paas.dev",
	"environments.paas.dev",
	"functions.paas.dev",
	"functionversions.paas.dev",
	"gitcredentials.paas.dev",
	"githubinstallations.paas.dev",
	"jobs.paas.dev",
	"kvstores.paas.dev",
	"releases.paas.dev",
	"storagecells.paas.dev",
	"volumes.paas.dev",
	"workspaces.paas.dev",
	"backups.postgresql.cnpg.io",
	"canaries.flagger.app",
	"certificates.cert-manager.io",
	"ciliumnetworkpolicies.cilium.io",
	"clusters.postgresql.cnpg.io",
	"databases.postgresql.cnpg.io",
	"configurations.serving.knative.dev",
	"ingressroutes.traefik.io",
	"middlewares.traefik.io",
	"objectstores.barmancloud.cnpg.io",
	"revisions.serving.knative.dev",
	"scheduledbackups.postgresql.cnpg.io",
}

// compositionPart is one row of the composition category (design 6.4).
type compositionPart struct {
	name string
	run  func(ctx context.Context, target Target) (string, error)
}

// checkComposition checks the cluster's architecture, CRDs and components.
// It reads only a cluster that has the registered issuer: with the kubeconfig
// of another, that cluster would pass for this one. info is the registration,
// nil if the cluster is not registered as configured. It also returns the
// cluster if it is the registered one, else nil.
func checkComposition(ctx context.Context, cfg clusterconfig.Config, info *projectv1.ClusterInfo,
	opts Options, deps Deps) (preflight.Report, *Target) {
	parts := []compositionPart{
		{"composition.nodes", func(ctx context.Context, t Target) (string, error) {
			return preflight.CheckNodes(ctx, t.Kube, info.GetArch())
		}},
		{"composition.crds", checkCRDs},
		{"composition.components", func(ctx context.Context, t Target) (string, error) {
			return waitForComponents(ctx, t.Kube, opts)
		}},
	}
	target, detail, err := registeredTarget(ctx, cfg, info, opts, deps)
	cluster := preflight.Check{Name: "composition.cluster", Status: preflight.StatusPass, Detail: detail}
	if err != nil {
		cluster.Status, cluster.Detail = preflight.StatusFail, err.Error()
	}
	report := preflight.Report{cluster}
	for _, part := range parts {
		check := preflight.Check{Name: part.name, Status: preflight.StatusFail,
			Detail: "not checked: composition.cluster failed"}
		if cluster.Status == preflight.StatusPass {
			check = runPart(ctx, part, target, opts)
		}
		report = append(report, check)
	}
	if cluster.Status != preflight.StatusPass {
		return report, nil
	}
	return report, &target
}

func runPart(ctx context.Context, part compositionPart, target Target, opts Options) preflight.Check {
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	detail, err := part.run(bounded, target)
	if err != nil {
		// One line per problem, in a table cell.
		return preflight.Check{Name: part.name, Status: preflight.StatusFail,
			Detail: strings.ReplaceAll(err.Error(), "\n", "; ")}
	}
	return preflight.Check{Name: part.name, Status: preflight.StatusPass, Detail: detail}
}

// registeredTarget connects to the cluster and sees that it is the one that is
// registered, which IAM tells apart by its issuer.
func registeredTarget(ctx context.Context, cfg clusterconfig.Config, info *projectv1.ClusterInfo,
	opts Options, deps Deps) (Target, string, error) {
	if info == nil {
		return Target{}, "", errors.New("not checked: the cluster is not registered as configured")
	}
	target, err := deps.Target()
	if err != nil {
		return Target{}, "", fmt.Errorf("connect to the cluster: %w", err)
	}
	bounded, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	issuer, err := target.Issuer(bounded)
	if err != nil {
		return Target{}, "", fmt.Errorf("read the issuer: %w", err)
	}
	if issuer != info.GetOidcIssuer() {
		return Target{}, "", fmt.Errorf("issuer %s is not the registered %q: is kubeconfigFile cluster %s's?",
			issuer, info.GetOidcIssuer(), cfg.ID)
	}
	return target, "the kubeconfig reaches the cluster with the registered issuer " + issuer, nil
}

func checkCRDs(ctx context.Context, target Target) (string, error) {
	var problems []error
	for _, name := range RequiredCRDs {
		crd, err := target.Extensions.ApiextensionsV1().CustomResourceDefinitions().Get(ctx, name, metav1.GetOptions{})
		switch {
		case apierrors.IsNotFound(err):
			problems = append(problems, fmt.Errorf("%s is missing", name))
		case err != nil:
			return "", fmt.Errorf("get the CRD %s: %w", name, err)
		case !established(crd):
			problems = append(problems, fmt.Errorf("%s is not established", name))
		}
	}
	if len(problems) > 0 {
		return "", errors.Join(problems...)
	}
	return fmt.Sprintf("the %d required CRDs are established", len(RequiredCRDs)), nil
}

func established(crd *apiextensionsv1.CustomResourceDefinition) bool {
	for _, c := range crd.Status.Conditions {
		if c.Type == apiextensionsv1.Established {
			return c.Status == apiextensionsv1.ConditionTrue
		}
	}
	return false
}

// waitForComponents waits, as some become ready only after join stores their
// clients.
func waitForComponents(ctx context.Context, kube kubernetes.Interface, opts Options) (string, error) {
	err := WaitFor(ctx, opts.Interval, func(ctx context.Context) error {
		var problems []error
		for _, c := range Components {
			if err := componentReady(ctx, kube, c); err != nil {
				problems = append(problems, fmt.Errorf("%s/%s: %w", c.Namespace, c.Name, err))
			}
		}
		return errors.Join(problems...)
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("the %d components are rolled out and ready", len(Components)), nil
}

func componentReady(ctx context.Context, kube kubernetes.Interface, c Component) error {
	switch c.Kind {
	case KindDeployment:
		deployment, err := kube.AppsV1().Deployments(c.Namespace).Get(ctx, c.Name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get the Deployment: %w", err)
		}
		return rolledOut(deployment)
	case KindDaemonSet:
		set, err := kube.AppsV1().DaemonSets(c.Namespace).Get(ctx, c.Name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get the DaemonSet: %w", err)
		}
		return daemonSetRolledOut(set)
	default:
		return fmt.Errorf("unknown kind %q", c.Kind)
	}
}

// daemonSetRolledOut requires a Pod of the current template, available, on
// every node that is to run one.
func daemonSetRolledOut(d *appsv1.DaemonSet) error {
	st := d.Status
	want := st.DesiredNumberScheduled
	if st.ObservedGeneration < d.Generation {
		return errors.New("the rollout is not complete: the controller has not seen the latest change")
	}
	if want == 0 {
		return errors.New("no node runs the DaemonSet")
	}
	if st.UpdatedNumberScheduled != want || st.NumberAvailable != want {
		return fmt.Errorf("the rollout is not complete: want %d, %d updated, %d available",
			want, st.UpdatedNumberScheduled, st.NumberAvailable)
	}
	return nil
}
