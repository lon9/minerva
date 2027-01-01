package devcluster

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
)

// capacityEnv opts in to the ADR-0082 Phase 0 measurement and is the number of
// Applications to create. It writes tens of thousands of objects to the dev
// cluster, so it is never part of the default run.
const capacityEnv = "MINERVA_ETCD_CAPACITY_APPS"

// capacityQPSEnv lowers the write rate for hosts whose etcd fsync cannot keep
// up (WSL2 timed out at 800 QPS with 10,000 Applications).
const capacityQPSEnv = "MINERVA_ETCD_CAPACITY_QPS"

const (
	releasesPerApp   = 10 // RELEASE_RETENTION_COUNT default
	buildsPerApp     = 10 // finished Builds kept until BUILD_UNREFERENCED_TTL
	configsPerApp    = 3
	namespacesInTest = 20
	loadWorkers      = 32
	loadQPS          = 800
)

type etcdStatus struct {
	DBSize      int64 `json:"dbSize"`
	DBSizeInUse int64 `json:"dbSizeInUse"`
}

// etcdStatusNow runs etcdctl inside the kind control-plane's etcd Pod.
func etcdStatusNow(t *testing.T, kubeconfig string) etcdStatus {
	t.Helper()
	out, err := exec.Command("kubectl", "--kubeconfig", kubeconfig, "-n", "kube-system", "exec", "etcd-minerva-dev-control-plane", "--",
		"etcdctl", "--endpoints=https://127.0.0.1:2379",
		"--cacert=/etc/kubernetes/pki/etcd/ca.crt", "--cert=/etc/kubernetes/pki/etcd/server.crt", "--key=/etc/kubernetes/pki/etcd/server.key",
		"endpoint", "status", "--write-out=json").Output()
	require.NoError(t, err, "etcdctl endpoint status")
	var parsed []struct {
		Status etcdStatus `json:"Status"`
	}
	require.NoError(t, json.Unmarshal(out, &parsed))
	require.Len(t, parsed, 1)
	return parsed[0].Status
}

func heapAfterGC() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func envVars(n int) []paasv1beta1.EnvVar {
	out := make([]paasv1beta1.EnvVar, n)
	for i := range out {
		out[i] = paasv1beta1.EnvVar{Name: fmt.Sprintf("SERVICE_SETTING_%02d", i), Value: strings.Repeat("v", 24)}
	}
	return out
}

// appObjects is one Application with the history ADR-0083 lets it keep, sized
// like a real one: env vars, probes, scaling, conditions on every status.
func appObjects(namespace string, n int) []client.Object {
	projectID, environmentID := fmt.Sprintf("00000000-0000-4000-8000-%012d", n), fmt.Sprintf("00000000-0000-4000-9000-%012d", n)
	appName := workloadid.New(workloadid.Application)
	labels := func() map[string]string {
		return map[string]string{
			paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: environmentID, paasv1beta1.LabelApplicationID: appName,
		}
	}
	now := metav1.Now()
	conditions := []metav1.Condition{
		{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Reconciled", Message: "all resources reconciled", LastTransitionTime: now},
		{Type: "Progressing", Status: metav1.ConditionFalse, Reason: "Complete", Message: "rollout complete", LastTransitionTime: now},
	}
	objs := []client.Object{&paasv1beta1.Application{
		Name: appName, Namespace: namespace, Labels: labels(),
		Spec: paasv1beta1.ApplicationSpec{
			DisplayName: "capacity-" + strconv.Itoa(n), Kind: paasv1beta1.ApplicationKindWeb, Name: "cap" + strconv.Itoa(n),
			AutoBuild: &paasv1beta1.AutoBuildSpec{Enabled: true, URL: "https://git.example.test/acme/service.git", Branch: "main"},
			Scaling:   &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 4, Metric: paasv1beta1.ScalingMetricCPU, TargetUtilization: 70},
			Resources: &paasv1beta1.ResourceSpec{Requests: corev1.ResourceList{corev1.ResourceCPU: mustQty("100m"), corev1.ResourceMemory: mustQty("128Mi")}},
		},
	}}
	for range buildsPerApp {
		objs = append(objs, &paasv1beta1.Build{
			Name: workloadid.New(workloadid.Build), Namespace: namespace, Labels: labels(),
			Spec: paasv1beta1.BuildSpec{
				ApplicationRef: appName, Destination: paasv1beta1.BuildDestination{Repository: appName},
				Source:  paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{URL: "https://git.example.test/acme/service.git", Ref: strings.Repeat("a", 40)}},
				Builder: paasv1beta1.BuilderBuildKit,
			},
		})
	}
	for i := range releasesPerApp {
		objs = append(objs, &paasv1beta1.Release{
			Name: workloadid.New(workloadid.Release), Namespace: namespace, Labels: labels(),
			Spec: paasv1beta1.ReleaseSpec{
				ApplicationRef: appName, BuildRef: "build-" + strconv.Itoa(i), ConfigRef: "cfg-1",
				Container:       paasv1beta1.ContainerSpec{Port: 8080, Env: envVars(8)},
				RolloutStrategy: paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutRollingUpdate},
			},
			Status: paasv1beta1.ReleaseStatus{Phase: paasv1beta1.ReleasePhaseSuperseded, Conditions: conditions},
		})
	}
	for i := 1; i <= configsPerApp; i++ {
		data := map[string]string{}
		for k := range 10 {
			data[fmt.Sprintf("SETTING_%02d", k)] = strings.Repeat("x", 32)
		}
		objs = append(objs, &paasv1beta1.ConfigRevision{
			Name: paasv1beta1.ConfigRevisionName("app-"+appName, int32(i)), Namespace: namespace, Labels: labels(),
			Spec: paasv1beta1.ConfigRevisionSpec{ConfigName: "app-" + appName, Revision: int32(i), Data: data, SecretName: "sec-" + appName, SecretRefs: []paasv1beta1.SecretRef{{Name: "DB_PASSWORD", Secret: "db-password", Version: 1}, {Name: "API_KEY", Secret: "api-key", Version: 1}}},
		})
	}
	return objs
}

// TestEtcdCapacity_MeasuresObjectSizeAndCacheMemory is the ADR-0082 Phase 0
// measurement: etcd growth and controller-runtime cache memory per Application
// (1 Application + 10 Builds + 10 Releases + 3 ConfigRevisions). The numbers
// are logged for the sizing decision; the assertions only check the run was
// real (every object landed and the database grew).
func TestEtcdCapacity_MeasuresObjectSizeAndCacheMemory(t *testing.T) {
	raw := os.Getenv(capacityEnv)
	if raw == "" {
		t.Skipf("set %s=<applications> to run the etcd capacity measurement", capacityEnv)
	}
	apps, err := strconv.Atoi(raw)
	require.NoError(t, err)
	c := connectCluster(t)
	kubeconfig := os.Getenv(kubeconfigEnv)
	if kubeconfig == "" {
		home, _ := os.UserHomeDir()
		kubeconfig = home + "/.local/state/minerva/dev-cluster/kubeconfig"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()

	qps := loadQPS
	if raw := os.Getenv(capacityQPSEnv); raw != "" {
		qps, err = strconv.Atoi(raw)
		require.NoError(t, err)
	}
	cfg := rest.CopyConfig(c.cfg)
	cfg.QPS, cfg.Burst = float32(qps), qps*2
	fast, err := client.New(cfg, client.Options{Scheme: c.ctrl.Scheme()})
	require.NoError(t, err)

	// Arrange
	runID := time.Now().Unix()
	namespaces := make([]string, namespacesInTest)
	for i := range namespaces {
		namespaces[i] = fmt.Sprintf("capacity-%d-%02d", runID, i)
		require.NoError(t, fast.Create(ctx, &corev1.Namespace{Name: namespaces[i]}))
	}
	t.Cleanup(func() {
		for _, ns := range namespaces {
			_ = fast.Delete(context.Background(), &corev1.Namespace{Name: ns})
		}
	})
	before := etcdStatusNow(t, kubeconfig)

	// Act: create the objects.
	jobs := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var created int
	var firstErr error
	for range loadWorkers {
		wg.Go(func() {
			for n := range jobs {
				for _, obj := range appObjects(namespaces[n%namespacesInTest], n) {
					// Create drops status (subresource), so keep it to write afterwards.
					rel, isRelease := obj.(*paasv1beta1.Release)
					var wantStatus paasv1beta1.ReleaseStatus
					if isRelease {
						wantStatus = *rel.Status.DeepCopy()
					}
					err := fast.Create(ctx, obj)
					if err == nil && isRelease {
						rel.Status = wantStatus
						err = fast.Status().Update(ctx, rel)
					}
					mu.Lock()
					if err != nil && firstErr == nil {
						firstErr = err
					}
					created++
					mu.Unlock()
				}
			}
		})
	}
	start := time.Now()
	for n := range apps {
		jobs <- n
	}
	close(jobs)
	wg.Wait()
	require.NoError(t, firstErr)
	t.Logf("created %d objects (%d Applications) in %s", created, apps, time.Since(start).Round(time.Second))

	// Let the apiserver's periodic compaction run so dbSizeInUse is meaningful.
	time.Sleep(10 * time.Second)
	after := etcdStatusNow(t, kubeconfig)
	grown := after.DBSizeInUse - before.DBSizeInUse
	require.Positive(t, grown, "etcd in-use size did not grow")
	t.Logf("etcd dbSize %d -> %d bytes, dbSizeInUse %d -> %d bytes", before.DBSize, after.DBSize, before.DBSizeInUse, after.DBSizeInUse)
	t.Logf("etcd in-use growth per object: %d bytes; per Application: %d bytes", grown/int64(created), grown/int64(apps))

	// CreateApplication's hostname uniqueness check lists Applications by label
	// across every namespace with a direct (uncached) client. The apiserver
	// cannot index labels, so a miss scans them all; time it at this size.
	for _, probe := range []struct {
		name string
		opts []client.ListOption
	}{
		{"cluster-wide label List, Limit 1, no match (hostname check)", []client.ListOption{client.MatchingLabels{paasv1beta1.LabelHostname: "no-such-host"}, client.Limit(1)}},
		{"single-namespace List (ListApplications)", []client.ListOption{client.InNamespace(namespaces[0])}},
	} {
		started := time.Now()
		var list paasv1beta1.ApplicationList
		require.NoError(t, fast.List(ctx, &list, probe.opts...))
		t.Logf("%s: %s with %d Applications in the cluster", probe.name, time.Since(started).Round(time.Millisecond), apps)
	}
	// Full lists, like a controller's initial sync or an orphan report.
	started := time.Now()
	var allApps paasv1beta1.ApplicationList
	require.NoError(t, fast.List(ctx, &allApps))
	t.Logf("cluster-wide List of all Applications: %s, %d items", time.Since(started).Round(time.Millisecond), len(allApps.Items))
	started = time.Now()
	var allReleases paasv1beta1.ReleaseList
	require.NoError(t, fast.List(ctx, &allReleases))
	t.Logf("cluster-wide List of all Releases: %s, %d items", time.Since(started).Round(time.Millisecond), len(allReleases.Items))
	allApps, allReleases = paasv1beta1.ApplicationList{}, paasv1beta1.ReleaseList{}

	// Cache memory: an informer cache over the four CRDs, like a service holds.
	heapBefore := heapAfterGC()
	ic, err := cache.New(cfg, cache.Options{Scheme: c.ctrl.Scheme()})
	require.NoError(t, err)
	for _, obj := range []client.Object{&paasv1beta1.Application{}, &paasv1beta1.Build{}, &paasv1beta1.Release{}, &paasv1beta1.ConfigRevision{}} {
		_, err := ic.GetInformer(ctx, obj)
		require.NoError(t, err)
	}
	cacheCtx, stop := context.WithCancel(ctx)
	defer stop()
	go func() { _ = ic.Start(cacheCtx) }()
	require.True(t, ic.WaitForCacheSync(ctx))
	heapWith := heapAfterGC()
	t.Logf("controller-runtime cache heap: %d bytes for %d objects (%d bytes/object)", heapWith-heapBefore, created, (heapWith-heapBefore)/uint64(created))
	runtime.KeepAlive(ic)
}

func mustQty(s string) resource.Quantity { return resource.MustParse(s) }
