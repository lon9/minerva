package join

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// Each orchestrator limits what its tenants reach on the public addresses of
// every cluster's nodes (SEC-018), so a cluster that joins changes the values
// of those joined before. Their orchestrators alone are applied, and only
// where nothing but those limits would change: the values directory may be
// behind a cluster, such as one wired by hand, whose client id helmfile does
// not read. A Platform cluster that runs workloads has an orchestrator too.

const (
	orchestratorRelease = "orchestrator"
	// egressLimitsEnv holds config.egressPortLimits; the chart leaves it out
	// when there is none.
	egressLimitsEnv = "PLATFORM_EGRESS_PORT_LIMITS"
)

var orchestratorDeployment = platformRelease{orchestratorRelease, "paas-system", "orchestrator"}

// orchestratorOf is the orchestrator of one cluster, and what it is to be
// applied with.
type orchestratorOf struct {
	id         string
	cluster    Cluster
	kubeconfig string
	helmfile   string
	// layers is the cluster's directory of the values directory.
	layers string
	// files are the generated values: a whole layer to write, except for
	// "default", whose layer the platform step writes.
	files       map[string][]byte
	writesLayer bool
	limits      []clustervalues.EgressPortLimit
}

// others are the registered workload clusters other than the joining one.
func (r *run) others() []*projectv1.ClusterInfo {
	others := slices.DeleteFunc(slices.Clone(r.plan.Registered), func(c *projectv1.ClusterInfo) bool {
		return c.GetClusterId() == r.cfg.ID || c.GetClusterId() == clustervalues.BundledClusterID
	})
	slices.SortFunc(others, func(a, b *projectv1.ClusterInfo) int {
		return strings.Compare(a.GetClusterId(), b.GetClusterId())
	})
	return others
}

// guardConnectedClusters wants the config file of each cluster joined before,
// for its kubeconfig, and makes sure each file and kubeconfig is of the
// cluster it names.
func (r *run) guardConnectedClusters(ctx context.Context) (string, error) {
	if r.plan.Inventory.Clusters == nil {
		return "", errors.New("not checked: the values directory is not ready")
	}
	given := map[string]clusterconfig.Connected{}
	var problems []error
	for _, cfg := range r.opts.Connected {
		if _, twice := given[cfg.ID]; twice {
			problems = append(problems, fmt.Errorf("the config file of %s is given twice", cfg.ID))
		}
		given[cfg.ID] = cfg
	}
	var targets []orchestratorOf
	var ids []string
	for _, registered := range r.others() {
		id := registered.GetClusterId()
		cfg, ok := given[id]
		delete(given, id)
		if !ok {
			problems = append(problems, fmt.Errorf("cluster %s: its egress limits change; give its config file "+
				"with --connected-config", id))
			continue
		}
		target, err := r.connectedTarget(ctx, cfg, registered)
		if err != nil {
			problems = append(problems, fmt.Errorf("cluster %s: %w", id, err))
			continue
		}
		targets, ids = append(targets, target), append(ids, id)
	}
	for _, id := range slices.Sorted(maps.Keys(given)) {
		problems = append(problems, fmt.Errorf("%s is not another joined cluster: remove its --connected-config", id))
	}
	if err := errors.Join(problems...); err != nil {
		return "", err
	}
	r.connected, r.connectedChecked = targets, true
	if len(ids) == 0 {
		return "no workload cluster was joined before", nil
	}
	return "has the config files of " + strings.Join(ids, ", "), nil
}

// connectedTarget checks the config file of a cluster joined before against
// the registry and the values directory, and its kubeconfig against the
// registered issuer.
func (r *run) connectedTarget(ctx context.Context, cfg clusterconfig.Connected, registered *projectv1.ClusterInfo) (orchestratorOf, error) {
	var none orchestratorOf
	connection := r.plan.Inventory.Clusters[cfg.ID]
	var problems []error
	differs := func(field, got, want, where string) {
		if got != want {
			problems = append(problems, fmt.Errorf("%s: the config file has %q, %s has %q", field, got, where, want))
		}
	}
	differs("arch", cfg.Arch, registered.GetArch(), "the registry")
	differs("apiServerURL", cfg.APIServerURL, registered.GetApiServerUrl(), "the registry")
	differs("valuesDir", cfg.ValuesDir, r.cfg.ValuesDir, "this run")
	problems = append(problems, connection.DiffersFrom(cfg))
	if err := errors.Join(problems...); err != nil {
		return none, err
	}
	cluster, err := r.deps.Connect(cfg.KubeconfigFile)
	if err != nil {
		return none, fmt.Errorf("connect with %s: %w", cfg.KubeconfigFile, err)
	}
	issuer, err := cluster.Issuer(ctx)
	if err != nil {
		return none, fmt.Errorf("read the issuer of the cluster in %s: %w", cfg.KubeconfigFile, err)
	}
	if issuer != registered.GetOidcIssuer() {
		return none, fmt.Errorf("%s is another cluster: its issuer is %s, the registered one is %s",
			cfg.KubeconfigFile, issuer, registered.GetOidcIssuer())
	}
	input := connection.Input(cfg.ID, registered.GetArch(), r.plan.Inventory.Platform)
	input.EgressPortLimits = r.plan.Inventory.EgressPortLimits()
	files, err := clustervalues.Render(input)
	if err != nil {
		return none, err
	}
	return orchestratorOf{id: cfg.ID, cluster: cluster, kubeconfig: cfg.KubeconfigFile, helmfile: workloadHelmfile,
		layers: cfg.ID, files: files, writesLayer: true, limits: input.EgressPortLimits}, nil
}

// defaultOrchestrator is that of a Platform cluster which runs workloads: its
// tenants reach the other clusters' nodes from it.
func (r *run) defaultOrchestrator() (orchestratorOf, error) {
	var none orchestratorOf
	if r.platform == nil {
		return none, errors.New("not checked: the Platform's cluster could not be reached")
	}
	limits := r.plan.Inventory.EgressPortLimits()
	values, err := clustervalues.PlatformOrchestratorValues(limits)
	if err != nil {
		return none, err
	}
	return orchestratorOf{id: clustervalues.BundledClusterID, cluster: r.platform,
		kubeconfig: r.cfg.Platform.KubeconfigFile, helmfile: sharedHelmfile, layers: clustervalues.PlatformDir,
		files: map[string][]byte{orchestratorRelease: values}, limits: limits}, nil
}

// guardOrchestrators renders what each orchestrator to update would be applied
// with, writing nothing to the values directory, and requires that the limits
// alone differ from what runs. The joining cluster's layers must not
// override its limits, and it must keep those it runs.
func (r *run) guardOrchestrators(ctx context.Context) (string, error) {
	if !r.connectedChecked {
		return "", errors.New("not checked: the clusters joined before could not be read")
	}
	problems := []error{clustervalues.EgressLimitConflicts(r.cfg.ValuesDir, r.cfg.ID)}
	if err := r.keepsOwnLimits(ctx); err != nil {
		problems = append(problems, fmt.Errorf("cluster %s: %w", r.cfg.ID, err))
	}
	return r.checkOrchestrators(ctx, problems)
}

// checkOrchestrators checks ahead the orchestrator of each other cluster, and
// has them updated if nothing, problems included, stands against it.
func (r *run) checkOrchestrators(ctx context.Context, problems []error) (string, error) {
	var targets []orchestratorOf
	if r.defaultRunsWorkloads() {
		shared, err := r.defaultOrchestrator()
		if err != nil {
			problems = append(problems, fmt.Errorf("cluster %s: %w", clustervalues.BundledClusterID, err))
		} else {
			targets = append(targets, shared)
		}
	}
	targets = append(targets, r.connected...)
	for _, target := range targets {
		if err := r.checkAhead(ctx, target); err != nil {
			problems = append(problems, fmt.Errorf("cluster %s: %w", target.id, err))
		}
	}
	if err := errors.Join(problems...); err != nil {
		return "", err
	}
	r.orchestrators = targets
	return fmt.Sprintf("only the egress limits of %d orchestrator(s) would change", len(targets)), nil
}

// keepsOwnLimits looks at the orchestrator the joining cluster runs, if it has
// one: the components step gives it the new limits, and with no other cluster
// to compare with, only this shows that an address was taken out. Its other
// fields are free to change.
func (r *run) keepsOwnLimits(ctx context.Context) error {
	if r.target == nil {
		return errors.New("not checked: the cluster could not be reached")
	}
	found, err := deploymentsOf(ctx, r.target, orchestratorDeployment)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return nil
	}
	if len(found) > 1 {
		return fmt.Errorf("%d Deployments run as %s: which limits run is unclear", len(found), orchestratorDeployment.serviceAccount)
	}
	containers, err := containersOf(found[0])
	if err != nil {
		return err
	}
	running, err := limitsOf(containers)
	if err != nil {
		return err
	}
	return keepsLimits(running, r.plan.Inventory.EgressPortLimits(), nil)
}

// checkAhead checks an orchestrator before anything is changed, with its
// generated layer in a directory of its own.
func (r *run) checkAhead(ctx context.Context, target orchestratorOf) (err error) {
	if err := clustervalues.EgressLimitConflicts(r.cfg.ValuesDir, target.layers); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "minerva-join-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	for release, values := range target.files {
		if err := os.WriteFile(filepath.Join(dir, release+".yaml"), values, 0o600); err != nil {
			return err
		}
	}
	return r.onlyLimitsChange(ctx, target, dir)
}

// onlyLimitsChange compares what helmfile renders with what runs. Its errors
// name what differs and never a value, which may hold a credential.
func (r *run) onlyLimitsChange(ctx context.Context, target orchestratorOf, generatedDir string) error {
	live, err := r.deploymentOf(ctx, target.cluster, orchestratorDeployment)
	if err != nil {
		return err
	}
	rendered, err := r.renderOrchestrator(ctx, target, generatedDir)
	if err != nil {
		return err
	}
	want, err := containersOf(rendered)
	if err != nil {
		return err
	}
	got, err := containersOf(live)
	if err != nil {
		return err
	}
	if differences := differingFields(got, want); len(differences) > 0 {
		return fmt.Errorf("applying the orchestrator would change more than its egress limits: %s. "+
			"Make the values directory and the checkout match what is installed (a client id that was set by hand "+
			"belongs in %s/bootstrap)", strings.Join(differences, ", "), target.layers)
	}
	planned, err := limitsOf(want)
	if err != nil {
		return err
	}
	if !sameLimits(planned, target.limits) {
		return fmt.Errorf("what helmfile renders does not have the generated %s: does a values layer override it?", egressLimitsEnv)
	}
	running, err := limitsOf(got)
	if err != nil {
		return err
	}
	return keepsLimits(running, target.limits, r.lifted)
}

// renderOrchestrator is the Deployment that a sync would apply.
func (r *run) renderOrchestrator(ctx context.Context, target orchestratorOf, generatedDir string) (*unstructured.Unstructured, error) {
	env := r.helmfileEnv(target.kubeconfig, target.layers)
	env["MINERVA_GENERATED_VALUES_DIR"] = generatedDir
	out, err := r.deps.Output(ctx, Command{Name: "helmfile", Args: r.orchestratorArgs(target, "template"), Env: env})
	if err != nil {
		return nil, fmt.Errorf("helmfile template: %w", err)
	}
	objects, err := decodeManifests(out)
	if err != nil {
		// The error could quote the output, which holds the values.
		return nil, errors.New("helmfile template did not print manifests")
	}
	for _, o := range objects {
		sa, _, _ := unstructured.NestedString(o.Object, "spec", "template", "spec", "serviceAccountName")
		if o.GetKind() == "Deployment" && sa == orchestratorDeployment.serviceAccount {
			return o, nil
		}
	}
	return nil, fmt.Errorf("%s renders no orchestrator Deployment", target.helmfile)
}

func (r *run) orchestratorArgs(target orchestratorOf, command string) []string {
	return []string{"-f", r.repoPath(target.helmfile), "-l", "name=" + orchestratorRelease, command}
}

// containersOf are the fields of the containers that the values decide, by
// container name, with env by variable name.
func containersOf(deployment *unstructured.Unstructured) (map[string]map[string]any, error) {
	list, _, err := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "containers")
	if err != nil || len(list) == 0 {
		return nil, errors.New("the workload has no containers to compare")
	}
	containers := map[string]map[string]any{}
	for _, raw := range list {
		container, ok := raw.(map[string]any)
		if !ok {
			return nil, errors.New("the workload has a container that cannot be read")
		}
		fields := map[string]any{}
		for _, field := range []string{"image", "command", "args", "envFrom"} {
			if value, ok := container[field]; ok {
				fields[field] = value
			}
		}
		env, _ := container["env"].([]any)
		for _, raw := range env {
			variable, ok := raw.(map[string]any)
			if !ok {
				return nil, errors.New("the workload has an env entry that cannot be read")
			}
			name, _ := variable["name"].(string)
			fields["env "+name] = withoutDefaults(variable)
		}
		name, _ := container["name"].(string)
		containers[name] = fields
	}
	return containers, nil
}

// withoutDefaults drops what an apiserver adds to, or leaves out of, an env
// entry it is given.
func withoutDefaults(variable map[string]any) map[string]any {
	out := maps.Clone(variable)
	if out["value"] == "" {
		delete(out, "value")
	}
	from, ok := out["valueFrom"].(map[string]any)
	if !ok {
		return out
	}
	from = maps.Clone(from)
	for source, defaulted := range map[string][2]string{"fieldRef": {"apiVersion", "v1"}, "resourceFieldRef": {"divisor", "0"}} {
		if ref, ok := from[source].(map[string]any); ok && ref[defaulted[0]] == defaulted[1] {
			ref = maps.Clone(ref)
			delete(ref, defaulted[0])
			from[source] = ref
		}
	}
	out["valueFrom"] = from
	return out
}

// differingFields names what differs between the containers, other than the
// egress limits.
func differingFields(got, want map[string]map[string]any) []string {
	var differences []string
	for _, container := range union(got, want) {
		before, after := got[container], want[container]
		if before == nil || after == nil {
			differences = append(differences, "container "+container)
			continue
		}
		for _, field := range union(before, after) {
			if field != "env "+egressLimitsEnv && !sameJSONValue(before[field], after[field]) {
				differences = append(differences, container+": "+field)
			}
		}
	}
	return differences
}

func union[V any](a, b map[string]V) []string {
	keys := slices.Concat(slices.Collect(maps.Keys(a)), slices.Collect(maps.Keys(b)))
	slices.Sort(keys)
	return slices.Compact(keys)
}

// sameJSONValue compares two decoded values whatever number types their
// decoders chose.
func sameJSONValue(a, b any) bool {
	left, leftErr := json.Marshal(a)
	right, rightErr := json.Marshal(b)
	return leftErr == nil && rightErr == nil && string(left) == string(right)
}

type envLimit struct {
	CIDR  string `json:"cidr"`
	Ports []int  `json:"ports"`
}

// limitsOf reads the limits the containers are given, none if the variable is
// not set.
func limitsOf(containers map[string]map[string]any) ([]envLimit, error) {
	for _, fields := range containers {
		variable, ok := fields["env "+egressLimitsEnv].(map[string]any)
		if !ok {
			continue
		}
		text, _ := variable["value"].(string)
		var limits []envLimit
		if err := json.Unmarshal([]byte(text), &limits); err != nil {
			return nil, fmt.Errorf("%s cannot be read", egressLimitsEnv)
		}
		return limits, nil
	}
	return nil, nil
}

func sameLimits(got []envLimit, want []clustervalues.EgressPortLimit) bool {
	return slices.EqualFunc(got, want, func(a envLimit, b clustervalues.EgressPortLimit) bool {
		return a.CIDR == b.CIDR && slices.Equal(a.Ports, b.Ports)
	})
}

// keepsLimits requires every range that is limited now to stay limited: an
// address that loses its limit is reachable on every port again. Only the
// ranges in lifted may, and only as they are: a wider one was not set for them.
func keepsLimits(running []envLimit, planned []clustervalues.EgressPortLimit, lifted []netip.Prefix) error {
	var problems []error
	for _, limit := range running {
		old, err := netip.ParsePrefix(limit.CIDR)
		if err != nil {
			problems = append(problems, fmt.Errorf("the running limit %q cannot be read", limit.CIDR))
			continue
		}
		covered := slices.ContainsFunc(planned, func(l clustervalues.EgressPortLimit) bool {
			next, err := netip.ParsePrefix(l.CIDR)
			return err == nil && next.Bits() <= old.Bits() && next.Contains(old.Addr())
		})
		if !covered && !slices.Contains(lifted, old) {
			problems = append(problems, fmt.Errorf("this would lift the running limit on %s: add the address to the "+
				"publicAddresses of its cluster, or if it is nobody's any more, apply the orchestrator without it first", old))
		}
	}
	return errors.Join(problems...)
}

// updateOthers applies the orchestrator of each cluster joined before with its
// new limits, and sees them running.
func (r *run) updateOthers(ctx context.Context) (string, error) {
	if len(r.orchestrators) == 0 {
		return "no cluster was joined before", nil
	}
	var done []string
	for _, target := range r.orchestrators {
		if err := r.updateOrchestrator(ctx, target); err != nil {
			return "", fmt.Errorf("cluster %s: %w (updated before it: %s)", target.id, err, orNone(done))
		}
		done = append(done, target.id)
	}
	return "the orchestrators of " + strings.Join(done, ", ") + " have the new egress limits", nil
}

func orNone(ids []string) string {
	if len(ids) == 0 {
		return "none"
	}
	return strings.Join(ids, ", ")
}

func (r *run) updateOrchestrator(ctx context.Context, target orchestratorOf) error {
	if target.writesLayer {
		if err := clustervalues.WriteGenerated(r.cfg.ValuesDir, target.id, target.files); err != nil {
			return err
		}
	}
	// Again: the steps before this one take a while.
	if err := r.onlyLimitsChange(ctx, target, clustervalues.GeneratedDir(r.cfg.ValuesDir, target.layers)); err != nil {
		return err
	}
	r.logf("applying the orchestrator of %s", target.id)
	err := r.deps.Run(ctx, Command{
		Name: "helmfile", Args: r.orchestratorArgs(target, "sync"),
		Env: r.helmfileEnv(target.kubeconfig, target.layers),
	})
	if err != nil {
		return fmt.Errorf("helmfile sync: %w", err)
	}
	// helmfile succeeds when a selector matches nothing, so look.
	live, err := r.deploymentOf(ctx, target.cluster, orchestratorDeployment)
	if err != nil {
		return err
	}
	containers, err := containersOf(live)
	if err != nil {
		return err
	}
	running, err := limitsOf(containers)
	if err != nil {
		return err
	}
	if !sameLimits(running, target.limits) {
		return fmt.Errorf("after the sync, %s of the Deployment is not what was applied", egressLimitsEnv)
	}
	return r.waitReady(ctx, target.cluster, "apps/v1", "Deployment", live.GetNamespace(), live.GetName(), rolledOut)
}
