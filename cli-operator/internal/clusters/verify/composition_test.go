package verify_test

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	extensionsfake "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/fake"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
)

const w3Issuer = "https://w3.example.com"

// workload is a joined cluster with everything in place; each test breaks one
// thing about it.
type workload struct {
	node       *corev1.Node
	objects    map[string]runtime.Object
	crds       map[string]*apiextensionsv1.CustomResourceDefinition
	issuer     string
	connectErr error
}

func rolledOutDaemonSet(namespace, name string) *appsv1.DaemonSet {
	return &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Generation: 2},
		Status: appsv1.DaemonSetStatus{ObservedGeneration: 2, DesiredNumberScheduled: 2,
			CurrentNumberScheduled: 2, UpdatedNumberScheduled: 2, NumberAvailable: 2},
	}
}

func establishedCRD(name string) *apiextensionsv1.CustomResourceDefinition {
	return &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Status: apiextensionsv1.CustomResourceDefinitionStatus{Conditions: []apiextensionsv1.CustomResourceDefinitionCondition{
			{Type: apiextensionsv1.Established, Status: apiextensionsv1.ConditionTrue}}},
	}
}

func joined() *workload {
	w := &workload{
		node: &corev1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: "node-1"},
			Status: corev1.NodeStatus{
				NodeInfo:   corev1.NodeSystemInfo{Architecture: "amd64"},
				Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			},
		},
		objects: map[string]runtime.Object{},
		crds:    map[string]*apiextensionsv1.CustomResourceDefinition{},
		issuer:  w3Issuer,
	}
	for _, c := range verify.Components {
		key := c.Namespace + "/" + c.Name
		if c.Kind == verify.KindDaemonSet {
			w.objects[key] = rolledOutDaemonSet(c.Namespace, c.Name)
		} else {
			w.objects[key] = deployment(c.Namespace, c.Name, 1)
		}
	}
	for _, name := range verify.RequiredCRDs {
		w.crds[name] = establishedCRD(name)
	}
	return w
}

func (w *workload) target() (verify.Target, error) {
	if w.connectErr != nil {
		return verify.Target{}, w.connectErr
	}
	objects := []runtime.Object{w.node}
	for _, o := range w.objects {
		objects = append(objects, o)
	}
	var crds []runtime.Object
	for _, c := range w.crds {
		crds = append(crds, c)
	}
	kube := fake.NewClientset(objects...)
	issueTokens(kube, clusterToken, nil)
	return verify.Target{
		Kube:         kube,
		Extensions:   extensionsfake.NewClientset(crds...),
		Alertmanager: working().call,
		Issuer:       func(context.Context) (string, error) { return w.issuer, nil },
	}, nil
}

var w3Existing = clusterconfig.Config{ID: "w3", Arch: "amd64",
	Distribution: clusterconfig.DistributionExisting, KubeconfigFile: "/etc/w3.kubeconfig"}

func compose(cfg clusterconfig.Config, w *workload) preflight.Report {
	d := deps(healthy(), w3Joined)
	d.Target = w.target
	return verify.Run(context.Background(), cfg, quick, d).Checks
}

var compositionChecks = []string{"composition.cluster", "composition.nodes", "composition.crds", "composition.components"}

func TestRun_PassesTheCompositionOfAJoinedCluster(t *testing.T) {
	report := compose(w3Existing, joined())

	for _, name := range compositionChecks {
		if c := status(t, report, name); c.Status != preflight.StatusPass {
			t.Errorf("%s = %+v", name, c)
		}
	}
}

func TestRun_NamesWhatTheCompositionLacks(t *testing.T) {
	const orchestrator, collector = "paas-system/orchestrator", "monitoring/log-collector"
	for name, tt := range map[string]struct {
		breakIt     func(*workload)
		check, want string
	}{
		"a node of another arch": {func(w *workload) { w.node.Status.NodeInfo.Architecture = "arm64" },
			"composition.nodes", "node-1 is arm64"},
		"a node that is not ready": {func(w *workload) { w.node.Status.Conditions = nil },
			"composition.nodes", "node-1 is not Ready"},
		"a missing CRD": {func(w *workload) { delete(w.crds, "releases.paas.dev") },
			"composition.crds", "releases.paas.dev is missing"},
		"a CRD that is not established": {func(w *workload) { w.crds["releases.paas.dev"].Status.Conditions = nil },
			"composition.crds", "releases.paas.dev is not established"},
		"a missing component": {func(w *workload) { delete(w.objects, orchestrator) },
			"composition.components", orchestrator},
		"a Deployment that is not ready": {func(w *workload) {
			w.objects[orchestrator].(*appsv1.Deployment).Status.ReadyReplicas = 0
		}, "composition.components", orchestrator},
		"a Deployment still rolling out": {func(w *workload) {
			w.objects[orchestrator].(*appsv1.Deployment).Status.ObservedGeneration = 1
		}, "composition.components", orchestrator},
		"a DaemonSet missing on a node": {func(w *workload) {
			w.objects[collector].(*appsv1.DaemonSet).Status.NumberAvailable = 1
		}, "composition.components", collector},
		"a DaemonSet with old Pods": {func(w *workload) {
			w.objects[collector].(*appsv1.DaemonSet).Status.UpdatedNumberScheduled = 1
		}, "composition.components", collector},
		"a DaemonSet the controller has not seen": {func(w *workload) {
			w.objects[collector].(*appsv1.DaemonSet).Status.ObservedGeneration = 1
		}, "composition.components", collector},
		"a DaemonSet that no node runs": {func(w *workload) {
			w.objects[collector].(*appsv1.DaemonSet).Status = appsv1.DaemonSetStatus{ObservedGeneration: 2}
		}, "composition.components", collector},
	} {
		t.Run(name, func(t *testing.T) {
			w := joined()
			tt.breakIt(w)

			report := compose(w3Existing, w)

			c := status(t, report, tt.check)
			if c.Status != preflight.StatusFail || !strings.Contains(c.Detail, tt.want) {
				t.Errorf("%s = %+v, want a failure naming %q", tt.check, c, tt.want)
			}
		})
	}
}

// A k3s cluster has a kubeconfig too, and is composed as any other.
func TestRun_PassesTheCompositionOfAK3sCluster(t *testing.T) {
	k3s := w3Existing
	k3s.Distribution = clusterconfig.DistributionK3s

	report := compose(k3s, joined())

	for _, check := range compositionChecks {
		if c := status(t, report, check); c.Status != preflight.StatusPass {
			t.Errorf("%s = %+v", check, c)
		}
	}
}

// A kubeconfig of another cluster would let that cluster's composition pass for this one.
func TestRun_DoesNotReadAClusterThatIsNotTheRegisteredOne(t *testing.T) {
	other := joined()
	other.issuer = "https://other.example.com"
	unreachable := joined()
	unreachable.connectErr = errors.New("bad kubeconfig")
	for name, tt := range map[string]struct {
		cfg  clusterconfig.Config
		w    *workload
		want string
	}{
		"another issuer": {w3Existing, other, "https://other.example.com"},
		"cannot connect": {w3Existing, unreachable, "bad kubeconfig"},
	} {
		t.Run(name, func(t *testing.T) {
			report := compose(tt.cfg, tt.w)

			if c := status(t, report, "composition.cluster"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, tt.want) {
				t.Errorf("composition.cluster = %+v, want a failure naming %q", c, tt.want)
			}
			for _, check := range compositionChecks[1:] {
				if c := status(t, report, check); c.Status != preflight.StatusFail {
					t.Errorf("%s = %+v, want it failed as not checked", check, c)
				}
			}
		})
	}
}

func TestRun_DoesNotCheckTheCompositionOfAnUnregisteredCluster(t *testing.T) {
	report := verify.Run(context.Background(), w3Existing, quick, deps(healthy())).Checks

	for _, check := range compositionChecks {
		if c := status(t, report, check); c.Status != preflight.StatusFail {
			t.Errorf("%s = %+v", check, c)
		}
	}
}

func repoFile(path string) string { return filepath.Join("../../../..", path) }

// Each release of the workload helmfile has its components in the list, so a new release is not
// forgotten. workload-rbac and paas-crds run nothing.
func TestComponents_CoverEveryWorkloadRelease(t *testing.T) {
	f, err := os.Open(repoFile("deploy/dev/cluster/stack-values/releases-workload.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	releases := map[string]string{}
	for scanner := bufio.NewScanner(f); scanner.Scan(); {
		if fields := strings.Fields(scanner.Text()); len(fields) >= 3 && !strings.HasPrefix(fields[0], "#") {
			releases[fields[0]] = fields[2]
		}
	}
	covered := map[string]bool{}
	for _, c := range verify.Components {
		if c.Release == "" {
			continue // installed by join itself, without a release
		}
		namespace, ok := releases[c.Release]
		if !ok || namespace != c.Namespace {
			t.Errorf("%+v: the workload releases have %q in %q", c, c.Release, namespace)
		}
		covered[c.Release] = true
	}
	for release := range releases {
		if runsNothing := release == "workload-rbac" || release == "paas-crds"; covered[release] == runsNothing {
			t.Errorf("release %s: covered = %v", release, covered[release])
		}
	}
}

func TestRequiredCRDs_HoldEveryPaasCRD(t *testing.T) {
	files, err := filepath.Glob(repoFile("deploy/helm/paas-crds/templates/paas.dev_*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no CRD of paas-crds: %v", err)
	}
	var want []string
	for _, file := range files {
		want = append(want, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "paas.dev_"), ".yaml")+".paas.dev")
	}
	var got []string
	for _, name := range verify.RequiredCRDs {
		if strings.HasSuffix(name, ".paas.dev") {
			got = append(got, name)
		}
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("paas.dev CRDs = %v, want %v", got, want)
	}
}

// What the Platform's services are given rights on in a workload cluster must exist there.
func TestRequiredCRDs_HoldEveryResourceTheWorkloadRBACGrants(t *testing.T) {
	components := []string{"application", "build", "config", "orchestrator", "release", "routing", "storage",
		"webhook", "database", "function", "functionDispatcher", "workloadobs"}
	args := []string{"template", "workload-rbac", repoFile("deploy/helm/workload-rbac"),
		"--set", "platformIdentity.mode=oidcUser", "--set", "serviceAccounts.create=false"}
	for _, c := range components {
		args = append(args, "--set", "components."+c+"=true")
	}
	out, err := exec.Command("helm", args...).Output()
	if err != nil {
		t.Fatalf("helm template: %v", err)
	}
	granted := 0
	for decoder := yaml.NewDecoder(strings.NewReader(string(out))); ; {
		var role struct {
			Kind  string `yaml:"kind"`
			Rules []struct {
				APIGroups []string `yaml:"apiGroups"`
				Resources []string `yaml:"resources"`
			} `yaml:"rules"`
		}
		if err := decoder.Decode(&role); err != nil {
			break
		}
		if role.Kind != "ClusterRole" && role.Kind != "Role" {
			continue
		}
		for _, rule := range role.Rules {
			for _, group := range rule.APIGroups {
				// The groups of Kubernetes itself have no dot or end in k8s.io.
				if !strings.Contains(group, ".") || strings.HasSuffix(group, "k8s.io") {
					continue
				}
				for _, resource := range rule.Resources {
					if strings.Contains(resource, "/") {
						continue
					}
					granted++
					if name := resource + "." + group; !slices.Contains(verify.RequiredCRDs, name) {
						t.Errorf("%s is granted but not required", name)
					}
				}
			}
		}
	}
	if granted == 0 {
		t.Fatal("the rendered chart grants no custom resource")
	}
}
