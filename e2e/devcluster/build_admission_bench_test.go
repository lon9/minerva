package devcluster

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// TST-06 / B-01: how long the build-controller's admission takes as the number of finished and
// waiting Builds grows. Set MINERVA_BUILD_ADMISSION_BENCH to "<finished>:<waiting>,..." (cumulative
// stages, e.g. "1000:0,1000:100,5000:100"). The cluster's own build-controller must be stopped: it
// would start Pods for the waiting Builds and race this test's reconciler.
const (
	buildBenchEnv     = "MINERVA_BUILD_ADMISSION_BENCH"
	buildBenchSamples = 15
	buildBenchQPS     = 800
)

func parseBuildBenchStages(t *testing.T, raw string) [][2]int {
	t.Helper()
	var stages [][2]int
	for _, s := range strings.Split(raw, ",") {
		f, w, ok := strings.Cut(strings.TrimSpace(s), ":")
		require.True(t, ok, "stage %q must be <finished>:<waiting>", s)
		fi, err := strconv.Atoi(f)
		require.NoError(t, err)
		wi, err := strconv.Atoi(w)
		require.NoError(t, err)
		stages = append(stages, [2]int{fi, wi})
	}
	return stages
}

func durationPercentile(d []time.Duration, p float64) time.Duration {
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[int(float64(len(s)-1)*p)]
}

func TestBuildAdmission_MeasuresAdmittedCostByBuildCount(t *testing.T) {
	raw := os.Getenv(buildBenchEnv)
	if raw == "" {
		t.Skipf("set %s=<finished>:<waiting>[,...] to run the Build admission measurement", buildBenchEnv)
	}
	stages := parseBuildBenchStages(t, raw)
	c := connectCluster(t)
	c.requireNoInClusterController(t, "build", "build-controller")
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()

	cfg := rest.CopyConfig(c.cfg)
	cfg.QPS, cfg.Burst = buildBenchQPS, buildBenchQPS*2
	fast, err := client.New(cfg, client.Options{Scheme: c.ctrl.Scheme()})
	require.NoError(t, err)

	runID := time.Now().Unix()
	namespaces := make([]string, namespacesInTest)
	for i := range namespaces {
		namespaces[i] = fmt.Sprintf("bench-build-%d-%02d", runID, i)
		require.NoError(t, fast.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespaces[i]}}))
	}
	t.Cleanup(func() {
		for _, ns := range namespaces {
			_ = fast.Delete(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})
		}
	})

	// One live Pod labelled as a Build's Pod takes the only global slot, so every waiting
	// Build is refused by admitted() without any Pod being created.
	holder := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "slot-holder", Namespace: namespaces[0], Labels: map[string]string{paasv1beta1.LabelBuildID: "holder"}},
		Spec: corev1.PodSpec{
			NodeSelector: map[string]string{"bench": "unschedulable"},
			Containers:   []corev1.Container{{Name: "c", Image: "registry.k8s.io/pause:3.9"}},
		},
	}
	// The namespace's default ServiceAccount appears a moment after the namespace does.
	var holderErr error
	require.Eventuallyf(t, func() bool { holderErr = fast.Create(ctx, holder); return holderErr == nil },
		30*time.Second, 500*time.Millisecond, "create slot holder: %v", holderErr)

	r := c.buildReconciler(&recordingTagDeleter{})
	r.Config.UnreferencedTTL = 0
	r.Config.ConcurrencyPerEnv = 1
	r.Config.ConcurrencyGlobal = 1

	// A finished Build has dropped LabelBuildActive; an unfinished one carries it (as BuildService creates it).
	newBuild := func(i int, active bool) *paasv1beta1.Build {
		b := &paasv1beta1.Build{
			ObjectMeta: metav1.ObjectMeta{
				Name: fmt.Sprintf("b-%d-%d", time.Now().UnixNano(), i), Namespace: namespaces[i%len(namespaces)],
				Labels: map[string]string{paasv1beta1.LabelProjectID: "bench"},
			},
			Spec: paasv1beta1.BuildSpec{
				Destination: paasv1beta1.BuildDestination{Repository: "web"},
				Source: paasv1beta1.BuildSource{
					Type: paasv1beta1.BuildSourceGit,
					Git:  &paasv1beta1.GitSource{URL: "https://git.example.test/acme/web.git", Ref: "main"},
				},
				Builder: paasv1beta1.BuilderBuildKit,
			},
		}
		if active {
			b.Labels[paasv1beta1.LabelBuildActive] = "true"
		}
		return b
	}
	seed := func(n int, finished bool) {
		require.NoError(t, forEachParallel(n, func(i int) error {
			b := newBuild(i, !finished)
			if err := fast.Create(ctx, b); err != nil || !finished {
				return err
			}
			done := metav1.NewTime(time.Now())
			b.Status = paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseSucceeded, CompletionTime: &done}
			return fast.Status().Update(ctx, b)
		}))
	}

	metric := func(name string) string {
		out, err := c.typed.CoreV1().RESTClient().Get().AbsPath("/metrics").DoRaw(ctx)
		if err != nil {
			return "n/a"
		}
		for _, l := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(l, name+" ") {
				return strings.TrimPrefix(l, name+" ")
			}
		}
		return "n/a"
	}

	probe := newBuild(0, true)
	probe.Namespace = namespaces[0]
	require.NoError(t, fast.Create(ctx, probe))
	// The reconciler leaves its finalizer on the probe; without clearing it the namespace hangs.
	t.Cleanup(func() {
		var left paasv1beta1.Build
		if err := fast.Get(context.Background(), client.ObjectKeyFromObject(probe), &left); err == nil {
			left.Finalizers = nil
			_ = fast.Update(context.Background(), &left)
		}
	})

	haveFinished, haveWaiting := 0, 0
	for _, st := range stages {
		seed(st[0]-haveFinished, true)
		haveFinished = st[0]
		seed(st[1]-haveWaiting, false)
		haveWaiting = st[1]

		var listTimes, reconcileTimes []time.Duration
		for i := 0; i < buildBenchSamples; i++ {
			var bl paasv1beta1.BuildList
			s := time.Now()
			require.NoError(t, fast.List(ctx, &bl))
			listTimes = append(listTimes, time.Since(s))

			s = time.Now()
			res, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(probe)})
			reconcileTimes = append(reconcileTimes, time.Since(s))
			require.NoError(t, err)
			require.Positive(t, res.RequeueAfter, "the probe must be refused so it polls")
		}
		t.Logf("B-01 finished=%d waiting=%d | LIST builds p50=%v p99=%v | admitted+reconcile p50=%v p99=%v | apiserver rss=%s heap=%s",
			st[0], st[1], durationPercentile(listTimes, .5), durationPercentile(listTimes, .99),
			durationPercentile(reconcileTimes, .5), durationPercentile(reconcileTimes, .99),
			metric("process_resident_memory_bytes"), metric("go_memstats_heap_alloc_bytes"))
	}
}
