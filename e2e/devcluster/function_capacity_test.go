package devcluster

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/orchestrator"
)

// functionCapacityEnv opts in to the Function capacity measurement (the FaaS
// spike's S4 on the real reconciler) and is the number of Functions to create.
// It leaves Knative thousands of Revisions to converge, so it is never part of
// the default run.
const functionCapacityEnv = "MINERVA_ETCD_CAPACITY_FUNCTIONS"

const (
	// functionCapacityReadyTimeout bounds how long Knative gets to converge the
	// Revisions; the spike saw about 7 minutes per 1,000.
	functionCapacityReadyTimeout = 40 * time.Minute
	// A digest-pinned reference makes Knative skip tag resolution, so no
	// registry is contacted; initial-scale 0 keeps every Function at no Pods.
	functionCapacityImage = "registry.example.test/capacity/fn@sha256:0000000000000000000000000000000000000000000000000000000000000000"

	annotationInitialScale = "autoscaling.knative.dev/initial-scale"
	knativeServingNS       = "knative-serving"
)

// zeroInitialScaleClient adds initial-scale 0 to every Configuration the
// reconciler writes, so a Revision never starts a Pod. Production leaves the
// Knative default (1) in place; Pods are not part of what is measured here.
type zeroInitialScaleClient struct{ client.Client }

func (c zeroInitialScaleClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	setInitialScaleZero(obj)
	return c.Client.Create(ctx, obj, opts...)
}

func (c zeroInitialScaleClient) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	setInitialScaleZero(obj)
	return c.Client.Update(ctx, obj, opts...)
}

func setInitialScaleZero(obj client.Object) {
	u, ok := obj.(*unstructured.Unstructured)
	if !ok || u.GetKind() != orchestrator.FunctionConfigurationGVK.Kind {
		return
	}
	_ = unstructured.SetNestedField(u.Object, "0", "spec", "template", "metadata", "annotations", annotationInitialScale)
}

// functionObjects is one Function the way CreateFunction and DeployFunction
// leave it: the Function, its active FunctionVersion and the finished Build.
func functionObjects(namespace string, n int) (*paasv1beta1.Function, *paasv1beta1.FunctionVersion, *paasv1beta1.Build) {
	projectID, environmentID := fmt.Sprintf("00000000-0000-4000-8000-%012d", n), fmt.Sprintf("00000000-0000-4000-9000-%012d", n)
	fnName, verName, buildName := workloadid.New(workloadid.Function), workloadid.New(workloadid.FunctionVersion), workloadid.New(workloadid.Build)
	labels := map[string]string{
		paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: environmentID,
		paasv1beta1.LabelHostname: fnName,
	}
	fn := &paasv1beta1.Function{
		Name: fnName, Namespace: namespace, Labels: labels,
		Spec: paasv1beta1.FunctionSpec{
			DisplayName: "capacity-" + strconv.Itoa(n), Name: "cap" + strconv.Itoa(n), ActiveVersionRef: verName,
			Concurrency: 10, TimeoutSeconds: 60,
			Scaling: paasv1beta1.FunctionScaling{MinInstances: 0, MaxInstances: 5},
			Resources: &paasv1beta1.ResourceSpec{
				Requests: corev1.ResourceList{corev1.ResourceCPU: mustQty("50m"), corev1.ResourceMemory: mustQty("64Mi")},
				Limits:   corev1.ResourceList{corev1.ResourceMemory: mustQty("128Mi")},
			},
			Invocation: paasv1beta1.FunctionInvocation{Auth: paasv1beta1.FunctionAuthIAM},
		},
	}
	ver := &paasv1beta1.FunctionVersion{
		Name: verName, Namespace: namespace, Labels: labels,
		Spec: paasv1beta1.FunctionVersionSpec{
			FunctionRef: fnName, BuildRef: buildName,
			Container: paasv1beta1.FunctionContainerSpec{Env: envVars(8)},
		},
	}
	build := &paasv1beta1.Build{
		Name: buildName, Namespace: namespace, Labels: labels,
		Spec: paasv1beta1.BuildSpec{
			ApplicationRef: fnName, Destination: paasv1beta1.BuildDestination{Repository: fnName},
			Source:  paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{URL: "https://git.example.test/acme/fn.git", Ref: "main"}},
			Builder: paasv1beta1.BuilderBuildKit,
		},
	}
	return fn, ver, build
}

// forEachParallel runs fn for 0..count-1 on loadWorkers goroutines and returns
// the first error.
func forEachParallel(count int, fn func(i int) error) error {
	jobs := make(chan int)
	var wg sync.WaitGroup
	var once sync.Once
	var first error
	for range loadWorkers {
		wg.Go(func() {
			for i := range jobs {
				if err := fn(i); err != nil {
					once.Do(func() { first = err })
				}
			}
		})
	}
	for i := range count {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return first
}

func etcdctl(kubeconfig string, args ...string) *exec.Cmd {
	base := []string{"--kubeconfig", kubeconfig, "-n", "kube-system", "exec", "etcd-minerva-dev-control-plane", "--",
		"etcdctl", "--endpoints=https://127.0.0.1:2379",
		"--cacert=/etc/kubernetes/pki/etcd/ca.crt", "--cert=/etc/kubernetes/pki/etcd/server.crt", "--key=/etc/kubernetes/pki/etcd/server.key"}
	return exec.Command("kubectl", append(base, args...)...)
}

func etcdRevisionNow(t *testing.T, kubeconfig string) int64 {
	t.Helper()
	out, err := etcdctl(kubeconfig, "endpoint", "status", "--write-out=json").Output()
	require.NoError(t, err, "etcdctl endpoint status")
	var parsed []struct {
		Status struct {
			Header struct {
				Revision int64 `json:"revision"`
			} `json:"header"`
		} `json:"Status"`
	}
	require.NoError(t, json.Unmarshal(out, &parsed))
	require.Len(t, parsed, 1)
	return parsed[0].Status.Header.Revision
}

// compactAndDefrag makes dbSizeInUse reflect live data only; Knative rewrites
// its objects many times while converging, and without this the history from
// those writes would be counted.
func compactAndDefrag(t *testing.T, kubeconfig string) {
	t.Helper()
	rev := etcdRevisionNow(t, kubeconfig)
	for _, args := range [][]string{{"compaction", strconv.FormatInt(rev, 10)}, {"--command-timeout=300s", "defrag"}} {
		out, err := etcdctl(kubeconfig, args...).CombinedOutput()
		require.NoError(t, err, "etcdctl %v: %s", args, out)
	}
}

// knativeMemory reads the working set of every knative-serving Pod from the
// kubelets' summary API (the dev cluster has no metrics-server).
func (c *cluster) knativeMemory(ctx context.Context, t *testing.T) map[string]int64 {
	t.Helper()
	nodes, err := c.typed.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	require.NoError(t, err)
	out := map[string]int64{}
	for _, node := range nodes.Items {
		raw, err := c.typed.CoreV1().RESTClient().Get().AbsPath("/api/v1/nodes/" + node.Name + "/proxy/stats/summary").DoRaw(ctx)
		require.NoError(t, err)
		var summary struct {
			Pods []struct {
				PodRef struct {
					Name      string `json:"name"`
					Namespace string `json:"namespace"`
				} `json:"podRef"`
				Memory struct {
					WorkingSetBytes int64 `json:"workingSetBytes"`
				} `json:"memory"`
			} `json:"pods"`
		}
		require.NoError(t, json.Unmarshal(raw, &summary))
		for _, p := range summary.Pods {
			if p.PodRef.Namespace == knativeServingNS {
				out[p.PodRef.Name] = p.Memory.WorkingSetBytes
			}
		}
	}
	return out
}

// readyConfigurations counts the Function Configurations in the given
// Namespaces whose Revision Knative has made Ready.
func readyConfigurations(ctx context.Context, c client.Client, namespaces map[string]bool) (ready, total int, err error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(orchestrator.FunctionConfigurationGVK)
	if err := c.List(ctx, list, client.MatchingLabels{paasv1beta1.LabelWorkloadKind: paasv1beta1.WorkloadKindFunction}); err != nil {
		return 0, 0, err
	}
	for i := range list.Items {
		if !namespaces[list.Items[i].GetNamespace()] {
			continue
		}
		total++
		if name, _, _ := unstructured.NestedString(list.Items[i].Object, "status", "latestReadyRevisionName"); name != "" {
			ready++
		}
	}
	return ready, total, nil
}

// TestFunctionCapacity_MeasuresEtcdAndKnativeMemory is the FaaS spike's S4 on
// the production path: the real FunctionReconciler turns N Functions into
// Configurations, ServiceAccounts, IngressRoutes and Middlewares, Knative turns
// those into Revisions, and the numbers logged are the etcd growth per
// Function and the Knative control-plane memory. The assertions only check the
// run was real (every Function landed and the database grew).
func TestFunctionCapacity_MeasuresEtcdAndKnativeMemory(t *testing.T) {
	raw := os.Getenv(functionCapacityEnv)
	if raw == "" {
		t.Skipf("set %s=<functions> to run the Function capacity measurement", functionCapacityEnv)
	}
	functions, err := strconv.Atoi(raw)
	require.NoError(t, err)
	c := connectCluster(t)
	c.config.KnativeEnabled = true
	kubeconfig := os.Getenv(kubeconfigEnv)
	if kubeconfig == "" {
		home, _ := os.UserHomeDir()
		kubeconfig = home + "/.local/state/minerva/dev-cluster/kubeconfig"
	}
	ctx, cancel := context.WithTimeout(context.Background(), functionCapacityReadyTimeout+30*time.Minute)
	defer cancel()

	cfg := rest.CopyConfig(c.cfg)
	cfg.QPS, cfg.Burst = loadQPS, loadQPS*2
	fast, err := client.New(cfg, client.Options{Scheme: c.ctrl.Scheme()})
	require.NoError(t, err)
	reconciler := &orchestrator.FunctionReconciler{Client: zeroInitialScaleClient{fast}, Config: c.config}

	// Arrange
	runID := time.Now().Unix()
	namespaces := make([]string, namespacesInTest)
	inTest := map[string]bool{}
	for i := range namespaces {
		namespaces[i] = fmt.Sprintf("fncap-%d-%02d", runID, i)
		inTest[namespaces[i]] = true
		require.NoError(t, fast.Create(ctx, &corev1.Namespace{Name: namespaces[i]}))
	}
	t.Cleanup(func() {
		for _, ns := range namespaces {
			_ = fast.Delete(context.Background(), &corev1.Namespace{Name: ns})
		}
	})
	compactAndDefrag(t, kubeconfig)
	before := etcdStatusNow(t, kubeconfig)
	t.Logf("baseline: etcd dbSizeInUse %d bytes; knative-serving working set %v", before.DBSizeInUse, c.knativeMemory(ctx, t))

	keys := make([]types.NamespacedName, functions)
	reconcileAll := func() error {
		return forEachParallel(functions, func(i int) error {
			_, err := reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: keys[i]})
			return err
		})
	}

	// Act 1: create the Functions and let the reconciler write the Configurations.
	start := time.Now()
	require.NoError(t, forEachParallel(functions, func(n int) error {
		fn, ver, build := functionObjects(namespaces[n%namespacesInTest], n)
		keys[n] = types.NamespacedName{Namespace: fn.Namespace, Name: fn.Name}
		if err := fast.Create(ctx, build); err != nil {
			return err
		}
		build.Status.ImageRef = functionCapacityImage
		if err := fast.Status().Update(ctx, build); err != nil {
			return err
		}
		if err := fast.Create(ctx, ver); err != nil {
			return err
		}
		return fast.Create(ctx, fn)
	}))
	t.Logf("created %d Functions in %s", functions, time.Since(start).Round(time.Second))
	require.NoError(t, reconcileAll())
	t.Logf("first reconcile of %d Functions done after %s", functions, time.Since(start).Round(time.Second))

	// Act 2: wait for Knative to make every Revision Ready, then reconcile again
	// so the IngressRoutes (written only once the Version is Ready) exist too.
	var ready int
	for deadline := time.Now().Add(functionCapacityReadyTimeout); time.Now().Before(deadline); time.Sleep(30 * time.Second) {
		var total int
		ready, total, err = readyConfigurations(ctx, fast, inTest)
		require.NoError(t, err)
		t.Logf("%d/%d Configurations have a ready Revision after %s", ready, total, time.Since(start).Round(time.Second))
		if ready >= functions {
			break
		}
	}
	require.NoError(t, reconcileAll())

	// Measure.
	time.Sleep(30 * time.Second)
	compactAndDefrag(t, kubeconfig)
	after := etcdStatusNow(t, kubeconfig)
	grown := after.DBSizeInUse - before.DBSizeInUse
	require.Positive(t, grown, "etcd in-use size did not grow")
	t.Logf("etcd dbSizeInUse %d -> %d bytes (+%d)", before.DBSizeInUse, after.DBSizeInUse, grown)
	t.Logf("etcd in-use growth per Function: %d bytes (%d Functions, %d with a ready Revision)", grown/int64(functions), functions, ready)
	t.Logf("knative-serving working set after: %v", c.knativeMemory(ctx, t))
}
