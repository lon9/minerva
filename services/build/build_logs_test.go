package build_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

type fakePodLogs struct {
	data  []byte
	err   error
	calls int
}

func (f *fakePodLogs) PodLogs(_ context.Context, namespace, pod string) ([]byte, error) {
	f.calls++
	if namespace != testNS || pod != testBuildName {
		return nil, errors.New("unexpected pod " + namespace + "/" + pod)
	}
	return f.data, f.err
}

type fakeLogStore struct {
	putKeys    []string
	putData    [][]byte
	putErr     error
	deleteKeys []string
	deleteErr  error
}

func (f *fakeLogStore) Put(_ context.Context, key string, data []byte) (string, error) {
	f.putKeys = append(f.putKeys, key)
	f.putData = append(f.putData, data)
	if f.putErr != nil {
		return "", f.putErr
	}
	return "s3://sys-build-logs/" + key, nil
}

func (f *fakeLogStore) Delete(_ context.Context, key string) error {
	f.deleteKeys = append(f.deleteKeys, key)
	return f.deleteErr
}

type logsHarness struct {
	logs  *fakePodLogs
	store *fakeLogStore
	now   time.Time
}

func newLogsHarness() *logsHarness {
	return &logsHarness{
		logs:  &fakePodLogs{data: []byte("==> build <==\nhello\n")},
		store: &fakeLogStore{},
		now:   time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC),
	}
}

func (h *logsHarness) reconcile(t *testing.T, c client.Client) (reconcile.Result, error) {
	t.Helper()
	r := &build.BuildReconciler{
		Client: c, Scheme: c.Scheme(), Config: reconcilerConfig(),
		PodLogs: h.logs, LogStore: h.store, Now: func() time.Time { return h.now },
	}
	return r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})
}

const testBuildUID = "uid-1234"

// finishedBuild is a terminal git Build whose Pod still exists.
func terminalBuildWithPod(phase paasv1beta1.BuildPhase) (*paasv1beta1.Build, *corev1.Pod) {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.UID = testBuildUID
	b.Status.Phase = phase
	pod := &corev1.Pod{}
	pod.Name, pod.Namespace = testBuildName, testNS
	return b, pod
}

func expectedLogKey() string { return testNS + "/" + testBuildName + "-" + testBuildUID + ".log" }

func TestBuildLogs_archivesLogsOfSucceededBuildAndRecordsLogsRef(t *testing.T) {
	h := newLogsHarness()
	b, pod := terminalBuildWithPod(paasv1beta1.BuildPhaseSucceeded)
	c := reconcilerClient(t, b, pod)

	_, err := h.reconcile(t, c)

	require.NoError(t, err)
	require.Equal(t, []string{expectedLogKey()}, h.store.putKeys)
	require.Equal(t, h.logs.data, h.store.putData[0])
	got := getBuild(t, c)
	require.Equal(t, "s3://sys-build-logs/"+expectedLogKey(), got.Status.LogsRef)
	cond := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildLogsArchived)
	require.NotNil(t, cond)
	require.Equal(t, "True", string(cond.Status))
}

func TestBuildLogs_archivesLogsOfFailedBuildToo(t *testing.T) {
	h := newLogsHarness()
	b, pod := terminalBuildWithPod(paasv1beta1.BuildPhaseFailed)
	c := reconcilerClient(t, b, pod)

	_, err := h.reconcile(t, c)

	require.NoError(t, err)
	require.NotEmpty(t, getBuild(t, c).Status.LogsRef)
}

func TestBuildLogs_doesNotArchiveTwice(t *testing.T) {
	h := newLogsHarness()
	b, pod := terminalBuildWithPod(paasv1beta1.BuildPhaseSucceeded)
	b.Status.LogsRef = "s3://sys-build-logs/already"
	c := reconcilerClient(t, b, pod)

	_, err := h.reconcile(t, c)

	require.NoError(t, err)
	require.Zero(t, h.logs.calls)
	require.Empty(t, h.store.putKeys)
}

func TestBuildLogs_doesNotArchiveWhileBuildIsRunning(t *testing.T) {
	h := newLogsHarness()
	b, pod := terminalBuildWithPod(paasv1beta1.BuildPhaseRunning)
	pod.Status.Phase = corev1.PodRunning
	c := reconcilerClient(t, b, pod)

	_, err := h.reconcile(t, c)

	require.NoError(t, err)
	require.Empty(t, h.store.putKeys)
}

func TestBuildLogs_skipsWhenPodIsGone(t *testing.T) {
	h := newLogsHarness()
	b, _ := terminalBuildWithPod(paasv1beta1.BuildPhaseFailed)
	c := reconcilerClient(t, b)

	res, err := h.reconcile(t, c)

	require.NoError(t, err)
	require.Zero(t, res.RequeueAfter)
	require.Zero(t, h.logs.calls)
	require.Empty(t, getBuild(t, c).Status.LogsRef)
}

func TestBuildLogs_skipsExistingImageBuild(t *testing.T) {
	h := newLogsHarness()
	b, pod := terminalBuildWithPod(paasv1beta1.BuildPhaseSucceeded)
	b.Spec.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: "docker.io/library/nginx@" + digest}
	c := reconcilerClient(t, b, pod)

	_, err := h.reconcile(t, c)

	require.NoError(t, err)
	require.Zero(t, h.logs.calls)
}

func TestBuildLogs_storeFailureKeepsOutcomeRecordsConditionAndRetries(t *testing.T) {
	h := newLogsHarness()
	h.store.putErr = errors.New("storage unavailable")
	b, pod := terminalBuildWithPod(paasv1beta1.BuildPhaseSucceeded)
	b.Status.ImageRef = "reg/p/web@" + digest
	c := reconcilerClient(t, b, pod)

	res, err := h.reconcile(t, c)

	require.NoError(t, err)
	require.Positive(t, res.RequeueAfter)
	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseSucceeded, got.Status.Phase)
	require.Equal(t, "reg/p/web@"+digest, got.Status.ImageRef)
	require.Empty(t, got.Status.LogsRef)
	cond := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildLogsArchived)
	require.NotNil(t, cond)
	require.Equal(t, "False", string(cond.Status))
	require.Contains(t, cond.Message, "storage unavailable")
}

func TestBuildLogs_podLogReadFailureRetriesWithoutChangingOutcome(t *testing.T) {
	h := newLogsHarness()
	h.logs.err = errors.New("kubelet unreachable")
	b, pod := terminalBuildWithPod(paasv1beta1.BuildPhaseFailed)
	c := reconcilerClient(t, b, pod)

	res, err := h.reconcile(t, c)

	require.NoError(t, err)
	require.Positive(t, res.RequeueAfter)
	require.Equal(t, paasv1beta1.BuildPhaseFailed, getBuild(t, c).Status.Phase)
	require.Empty(t, h.store.putKeys)
}

func TestBuildLogs_retrySucceedsAfterEarlierFailure(t *testing.T) {
	h := newLogsHarness()
	h.store.putErr = errors.New("storage unavailable")
	b, pod := terminalBuildWithPod(paasv1beta1.BuildPhaseSucceeded)
	c := reconcilerClient(t, b, pod)
	_, err := h.reconcile(t, c)
	require.NoError(t, err)

	h.store.putErr = nil
	_, err = h.reconcile(t, c)

	require.NoError(t, err)
	got := getBuild(t, c)
	require.NotEmpty(t, got.Status.LogsRef)
	cond := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildLogsArchived)
	require.Equal(t, "True", string(cond.Status))
}

func TestBuildLogs_ttlExpiryWaitsForArchive(t *testing.T) {
	h := newLogsHarness()
	h.store.putErr = errors.New("storage unavailable")
	b, pod := terminalBuildWithPod(paasv1beta1.BuildPhaseSucceeded)
	// expireFinishedBuild measures against the real clock.
	done := metav1.NewTime(time.Now().Add(-48 * time.Hour))
	b.Status.CompletionTime = &done
	c := reconcilerClient(t, b, pod)
	cfg := reconcilerConfig()
	cfg.UnreferencedTTL = time.Hour
	r := &build.BuildReconciler{Client: c, Scheme: c.Scheme(), Config: cfg, PodLogs: h.logs, LogStore: h.store, Now: func() time.Time { return h.now }}

	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})

	require.NoError(t, err)
	require.False(t, buildGone(t, c), "a Build whose logs are not archived yet must not be expired")
}

func TestBuildLogs_finalizerAddedWhenLogStoreConfigured(t *testing.T) {
	h := newLogsHarness()
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))

	_, err := h.reconcile(t, c)

	require.NoError(t, err)
	require.Contains(t, getBuild(t, c).Finalizers, build.CleanupFinalizer)
}

func TestBuildLogs_finalizerDeletesLogObjectThenReleases(t *testing.T) {
	h := newLogsHarness()
	b := deletingBuild(h.now.Add(-time.Second))
	b.UID = testBuildUID
	c := reconcilerClient(t, b)

	_, err := h.reconcile(t, c)

	require.NoError(t, err)
	require.Equal(t, []string{expectedLogKey()}, h.store.deleteKeys)
	require.True(t, buildGone(t, c))
}

func TestBuildLogs_finalizerRetriesWhileWithinTimeout(t *testing.T) {
	h := newLogsHarness()
	h.store.deleteErr = errors.New("storage unavailable")
	b := deletingBuild(h.now.Add(-time.Minute))
	b.UID = testBuildUID
	c := reconcilerClient(t, b)

	_, err := h.reconcile(t, c)

	require.Error(t, err)
	require.False(t, buildGone(t, c))
}

func TestBuildLogs_finalizerReleasesAndCountsLeakAfterTimeout(t *testing.T) {
	h := newLogsHarness()
	h.store.deleteErr = errors.New("storage unavailable")
	b := deletingBuild(h.now.Add(-time.Hour))
	b.UID = testBuildUID
	c := reconcilerClient(t, b)
	leaked := 0
	r := &build.BuildReconciler{
		Client: c, Scheme: c.Scheme(), Config: reconcilerConfig(), PodLogs: h.logs, LogStore: h.store,
		Now: func() time.Time { return h.now }, OnCleanupLeaked: func() { leaked++ },
	}

	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})

	require.NoError(t, err)
	require.True(t, buildGone(t, c))
	require.Equal(t, 1, leaked)
}
