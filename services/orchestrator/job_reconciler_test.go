package orchestrator

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	testJobName = "job-aaaaaaaaaa"
	testRunID   = "abcde12345"
)

func testJob(mutate func(*paasv1beta1.JobSpec)) *paasv1beta1.Job {
	j := &paasv1beta1.Job{
		Name: testJobName, Namespace: testNS, UID: types.UID("job-uid"), Generation: 2,
		Labels: map[string]string{paasv1beta1.LabelProjectID: "p1", paasv1beta1.LabelEnvironmentID: "e1"},
		Spec: paasv1beta1.JobSpec{
			Name: "migrate", DisplayName: "migrate", BuildRef: buildID,
			Container:               paasv1beta1.JobContainerSpec{Command: []string{"migrate"}, Args: []string{"--all"}, Env: []paasv1beta1.EnvVar{{Name: "A", Value: "1"}}},
			ConcurrencyPolicy:       paasv1beta1.JobConcurrencyForbid,
			StartingDeadlineSeconds: 60, ActiveDeadlineSeconds: 3600, BackoffLimit: 2,
		},
	}
	if mutate != nil {
		mutate(&j.Spec)
	}
	return j
}

type jobHarness struct {
	t *testing.T
	c client.Client
}

func newJobHarness(t *testing.T, objs ...client.Object) *jobHarness {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Job{}, &batchv1.CronJob{}).Build()
	return &jobHarness{t: t, c: c}
}

func (h *jobHarness) reconcile() {
	h.t.Helper()
	r := &JobReconciler{Client: h.c, Config: jobTestConfig(), Now: func() time.Time { return fixedNow }}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testJobName})
	require.NoError(h.t, err)
}

const testJobGatewayURL = "http://gateway.test:8000"

func jobTestConfig() Config {
	return Config{WorkloadIdentityAudience: testAudience, GatewayURL: testJobGatewayURL}
}

func (h *jobHarness) exists(obj client.Object, name string) bool {
	h.t.Helper()
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: name}, obj)
	if apierrors.IsNotFound(err) {
		return false
	}
	require.NoError(h.t, err)
	return true
}

func (h *jobHarness) job() *paasv1beta1.Job {
	h.t.Helper()
	var j paasv1beta1.Job
	require.True(h.t, h.exists(&j, testJobName))
	return &j
}

func (h *jobHarness) ready() (string, metav1.ConditionStatus) {
	c := apimeta.FindStatusCondition(h.job().Status.Conditions, paasv1beta1.ConditionJobReady)
	if c == nil {
		return "", ""
	}
	return c.Reason, c.Status
}

func TestJobReconciler_scheduledJobCreatesACronJobOwnedByTheJob(t *testing.T) {
	// Arrange
	h := newJobHarness(t, testJob(func(s *paasv1beta1.JobSpec) { s.Schedule = "*/5 * * * *" }), imageBuild())

	// Act
	h.reconcile()

	// Assert
	var cj batchv1.CronJob
	require.True(t, h.exists(&cj, testJobName))
	require.Equal(t, "*/5 * * * *", cj.Spec.Schedule)
	require.Equal(t, "Etc/UTC", *cj.Spec.TimeZone)
	require.Equal(t, batchv1.ForbidConcurrent, cj.Spec.ConcurrencyPolicy)
	require.Equal(t, int64(60), *cj.Spec.StartingDeadlineSeconds)
	require.Equal(t, int32(10), *cj.Spec.SuccessfulJobsHistoryLimit)
	require.Equal(t, int32(10), *cj.Spec.FailedJobsHistoryLimit)
	run := cj.Spec.JobTemplate.Spec
	require.Equal(t, int64(3600), *run.ActiveDeadlineSeconds)
	require.Equal(t, int32(2), *run.BackoffLimit)
	require.Equal(t, paasv1beta1.JobTriggerSchedule, cj.Spec.JobTemplate.Labels[paasv1beta1.LabelJobTrigger])
	require.Equal(t, testJobName, cj.Spec.JobTemplate.Labels[paasv1beta1.LabelJobID])
	require.Len(t, cj.OwnerReferences, 1)
	require.Equal(t, "Job", cj.OwnerReferences[0].Kind)
	require.Equal(t, testJobName, cj.Labels[paasv1beta1.LabelJobID])
	reason, status := h.ready()
	require.Equal(t, reasonScheduled, reason)
	require.Equal(t, metav1.ConditionTrue, status)
	require.Equal(t, int64(2), h.job().Status.ObservedGeneration)
}

func TestJobReconciler_manualOnlyJobCreatesNoCronJob(t *testing.T) {
	h := newJobHarness(t, testJob(nil), imageBuild())

	h.reconcile()

	require.False(t, h.exists(&batchv1.CronJob{}, testJobName))
	reason, status := h.ready()
	require.Equal(t, reasonManualOnly, reason)
	require.Equal(t, metav1.ConditionTrue, status)
}

func TestJobReconciler_removingTheScheduleDeletesTheCronJob(t *testing.T) {
	// Arrange
	h := newJobHarness(t, testJob(func(s *paasv1beta1.JobSpec) { s.Schedule = "0 * * * *" }), imageBuild())
	h.reconcile()
	require.True(t, h.exists(&batchv1.CronJob{}, testJobName))
	j := h.job()
	j.Spec.Schedule = ""
	require.NoError(t, h.c.Update(context.Background(), j))

	// Act
	h.reconcile()

	// Assert
	require.False(t, h.exists(&batchv1.CronJob{}, testJobName))
}

func TestJobReconciler_changingTheScheduleUpdatesTheCronJobInPlace(t *testing.T) {
	h := newJobHarness(t, testJob(func(s *paasv1beta1.JobSpec) { s.Schedule = "0 * * * *" }), imageBuild())
	h.reconcile()
	j := h.job()
	j.Spec.Schedule = "30 2 * * *"
	require.NoError(t, h.c.Update(context.Background(), j))

	h.reconcile()

	var cj batchv1.CronJob
	require.True(t, h.exists(&cj, testJobName))
	require.Equal(t, "30 2 * * *", cj.Spec.Schedule)
}

func TestJobReconciler_podTemplateIsIsolatedAndCarriesTheWorkloadLabels(t *testing.T) {
	// Arrange
	h := newJobHarness(t, testJob(func(s *paasv1beta1.JobSpec) {
		s.Schedule = "0 * * * *"
		s.Resources = &paasv1beta1.ResourceSpec{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m")}}
	}), imageBuild())

	// Act
	h.reconcile()

	// Assert
	var cj batchv1.CronJob
	require.True(t, h.exists(&cj, testJobName))
	tpl := cj.Spec.JobTemplate.Spec.Template
	require.Equal(t, corev1.RestartPolicyNever, tpl.Spec.RestartPolicy)
	require.Equal(t, "gvisor", *tpl.Spec.RuntimeClassName)
	require.False(t, *tpl.Spec.AutomountServiceAccountToken)
	require.True(t, *tpl.Spec.SecurityContext.RunAsNonRoot)
	c := tpl.Spec.Containers[0]
	require.Equal(t, testImage, c.Image)
	require.Equal(t, []string{"migrate"}, c.Command)
	require.Equal(t, []string{"--all"}, c.Args)
	require.Contains(t, c.Env, corev1.EnvVar{Name: "A", Value: "1"})
	require.Empty(t, c.Ports)
	require.False(t, *c.SecurityContext.AllowPrivilegeEscalation)
	require.Equal(t, []corev1.Capability{"ALL"}, c.SecurityContext.Capabilities.Drop)
	require.Equal(t, "250m", c.Resources.Requests.Cpu().String())
	require.Equal(t, paasv1beta1.WorkloadKindJob, tpl.Labels[paasv1beta1.LabelWorkloadKind])
	require.Equal(t, testJobName, tpl.Labels[paasv1beta1.LabelWorkloadID])
	require.Equal(t, testJobName, tpl.Labels[paasv1beta1.LabelJobID])
	require.Equal(t, "p1", tpl.Labels[paasv1beta1.LabelProjectID])
}

func TestJobReconciler_configRevisionIsExpandedLikeAReleases(t *testing.T) {
	// Arrange
	cfg := &paasv1beta1.ConfigRevision{
		Name: "web-1", Namespace: testNS,
		Spec: paasv1beta1.ConfigRevisionSpec{ConfigName: "web", Revision: 1, Data: map[string]string{"A": "from-config", "B": "2"}, SecretName: "cfg-web-1"},
	}
	h := newJobHarness(t, testJob(func(s *paasv1beta1.JobSpec) { s.Schedule = "0 * * * *"; s.ConfigRef = "web-1" }), imageBuild(), cfg)

	h.reconcile()

	var cj batchv1.CronJob
	require.True(t, h.exists(&cj, testJobName))
	c := cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0]
	// The platform variables come first; then the ConfigRevision's data, with the Job's own env winning a clash.
	require.Equal(t, []corev1.EnvVar{{Name: "B", Value: "2"}, {Name: "A", Value: "1"}}, c.Env[len(platformEnv(testJob(nil).Labels, testJobGatewayURL)):])
	require.Equal(t, "cfg-web-1", c.EnvFrom[0].SecretRef.Name)
}

func TestJobReconciler_waitsForTheBuildImageAndDoesNotCreateACronJob(t *testing.T) {
	// Arrange: the Build has not pushed an image yet
	b := imageBuild()
	b.Status.ImageRef = ""
	h := newJobHarness(t, testJob(func(s *paasv1beta1.JobSpec) { s.Schedule = "0 * * * *" }), b)

	// Act
	h.reconcile()

	// Assert
	require.False(t, h.exists(&batchv1.CronJob{}, testJobName))
	reason, status := h.ready()
	require.Equal(t, reasonImageUnavailable, reason)
	require.Equal(t, metav1.ConditionFalse, status)
}

func TestJobReconciler_reportsAMissingConfigRevision(t *testing.T) {
	h := newJobHarness(t, testJob(func(s *paasv1beta1.JobSpec) { s.Schedule = "0 * * * *"; s.ConfigRef = "gone-1" }), imageBuild())

	h.reconcile()

	require.False(t, h.exists(&batchv1.CronJob{}, testJobName))
	reason, status := h.ready()
	require.Equal(t, reasonConfigNotFound, reason)
	require.Equal(t, metav1.ConditionFalse, status)
}

func TestJobReconciler_mirrorsTheCronJobsScheduleTimesIntoStatus(t *testing.T) {
	// Arrange
	h := newJobHarness(t, testJob(func(s *paasv1beta1.JobSpec) { s.Schedule = "0 * * * *" }), imageBuild())
	h.reconcile()
	var cj batchv1.CronJob
	require.True(t, h.exists(&cj, testJobName))
	last, ok := metav1.NewTime(fixedNow), metav1.NewTime(fixedNow.Add(-time.Hour))
	cj.Status.LastScheduleTime, cj.Status.LastSuccessfulTime = &last, &ok
	require.NoError(t, h.c.Status().Update(context.Background(), &cj))

	// Act
	h.reconcile()

	// Assert
	st := h.job().Status
	require.True(t, st.LastScheduleTime.Time.Equal(last.Time))
	require.True(t, st.LastSuccessTime.Time.Equal(ok.Time))
}

func requestRun(t *testing.T, h *jobHarness, runID string) {
	t.Helper()
	j := h.job()
	if j.Annotations == nil {
		j.Annotations = map[string]string{}
	}
	j.Annotations[paasv1beta1.JobRunAnnotation(runID)] = fixedNow.Format(time.RFC3339)
	require.NoError(t, h.c.Update(context.Background(), j))
}

func requestRunAt(t *testing.T, h *jobHarness, runID, value string) {
	t.Helper()
	j := h.job()
	if j.Annotations == nil {
		j.Annotations = map[string]string{}
	}
	j.Annotations[paasv1beta1.JobRunAnnotation(runID)] = value
	require.NoError(t, h.c.Update(context.Background(), j))
}

func TestJobReconciler_aRunRequestStartsABatchJobAndIsConsumed(t *testing.T) {
	// Arrange
	h := newJobHarness(t, testJob(nil), imageBuild())
	requestRun(t, h, testRunID)

	// Act
	h.reconcile()

	// Assert
	var run batchv1.Job
	require.True(t, h.exists(&run, paasv1beta1.JobRunName(testJobName, testRunID)))
	require.Equal(t, paasv1beta1.JobTriggerManual, run.Labels[paasv1beta1.LabelJobTrigger])
	require.Equal(t, testJobName, run.Labels[paasv1beta1.LabelJobID])
	require.Equal(t, int32(7*24*3600), *run.Spec.TTLSecondsAfterFinished)
	require.Equal(t, int64(3600), *run.Spec.ActiveDeadlineSeconds)
	require.Equal(t, int32(2), *run.Spec.BackoffLimit)
	require.Equal(t, paasv1beta1.WorkloadKindJob, run.Spec.Template.Labels[paasv1beta1.LabelWorkloadKind])
	require.Len(t, run.OwnerReferences, 1)
	require.Empty(t, paasv1beta1.JobRunRequests(h.job().Annotations))
}

func TestJobReconciler_aRunRequestIsIdempotentWhenTheBatchJobAlreadyExists(t *testing.T) {
	// Arrange: the Orchestrator crashed after creating the batch Job and before removing the annotation
	h := newJobHarness(t, testJob(nil), imageBuild())
	requestRun(t, h, testRunID)
	h.reconcile()
	requestRun(t, h, testRunID)

	// Act
	h.reconcile()

	// Assert
	var runs batchv1.JobList
	require.NoError(t, h.c.List(context.Background(), &runs, client.InNamespace(testNS)))
	require.Len(t, runs.Items, 1)
	require.Empty(t, paasv1beta1.JobRunRequests(h.job().Annotations))
}

func TestJobReconciler_aRunRequestWaitsWhileTheImageIsUnavailable(t *testing.T) {
	// Arrange
	b := imageBuild()
	b.Status.ImageRef = ""
	h := newJobHarness(t, testJob(nil), b)
	requestRun(t, h, testRunID)

	// Act
	h.reconcile()

	// Assert: nothing started, and the request is kept for when the image exists
	var runs batchv1.JobList
	require.NoError(t, h.c.List(context.Background(), &runs, client.InNamespace(testNS)))
	require.Empty(t, runs.Items)
	require.Equal(t, []string{testRunID}, paasv1beta1.JobRunRequests(h.job().Annotations))
}

func TestJobReconciler_twoRunRequestsStartTwoBatchJobs(t *testing.T) {
	h := newJobHarness(t, testJob(nil), imageBuild())
	requestRun(t, h, testRunID)
	requestRun(t, h, "zzzzz99999")

	h.reconcile()

	var runs batchv1.JobList
	require.NoError(t, h.c.List(context.Background(), &runs, client.InNamespace(testNS)))
	require.Len(t, runs.Items, 2)
}

func TestJobReconciler_dropsARunRequestThatWaitedTooLongInsteadOfStartingItLater(t *testing.T) {
	// Arrange: asked for long ago, while the image was gone
	b := imageBuild()
	b.Status.ImageRef = ""
	h := newJobHarness(t, testJob(nil), b)
	requestRunAt(t, h, testRunID, fixedNow.Add(-runRequestTTL-time.Minute).Format(time.RFC3339))
	img := &paasv1beta1.Build{}
	require.NoError(t, h.c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: buildID}, img))
	img.Status.ImageRef = testImage
	require.NoError(t, h.c.Update(context.Background(), img))

	// Act: the image is back
	h.reconcile()

	// Assert: the stale request neither starts a run nor lingers
	var runs batchv1.JobList
	require.NoError(t, h.c.List(context.Background(), &runs, client.InNamespace(testNS)))
	require.Empty(t, runs.Items)
	require.Empty(t, paasv1beta1.JobRunRequests(h.job().Annotations))
}

func TestJobReconciler_dropsExpiredRequestsEvenWhileTheImageIsUnavailable(t *testing.T) {
	b := imageBuild()
	b.Status.ImageRef = ""
	h := newJobHarness(t, testJob(nil), b)
	requestRunAt(t, h, testRunID, fixedNow.Add(-24*time.Hour).Format(time.RFC3339))
	requestRun(t, h, "zzzzz99999")

	h.reconcile()

	require.Equal(t, []string{"zzzzz99999"}, paasv1beta1.JobRunRequests(h.job().Annotations),
		"only the fresh request is kept for when the image exists")
}

func TestJobReconciler_treatsAnUnreadableRequestTimeAsExpired(t *testing.T) {
	h := newJobHarness(t, testJob(nil), imageBuild())
	requestRunAt(t, h, testRunID, "not-a-time")

	h.reconcile()

	var runs batchv1.JobList
	require.NoError(t, h.c.List(context.Background(), &runs, client.InNamespace(testNS)))
	require.Empty(t, runs.Items)
	require.Empty(t, paasv1beta1.JobRunRequests(h.job().Annotations))
}

func TestJobReconciler_oneFailingRunDoesNotBlockTheOthersOrTheStatus(t *testing.T) {
	// Arrange: creating the batch Job of one run keeps failing (e.g. refused by the apiserver)
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	badName := paasv1beta1.JobRunName(testJobName, "aaaaa00000")
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(testJob(nil), imageBuild()).
		WithStatusSubresource(&paasv1beta1.Job{}, &batchv1.CronJob{}).
		WithInterceptorFuncs(interceptor.Funcs{Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if obj.GetName() == badName {
				return apierrors.NewForbidden(schema.GroupResource{Group: "batch", Resource: "jobs"}, badName, errors.New("exceeded quota"))
			}
			return cl.Create(ctx, obj, opts...)
		}}).Build()
	h := &jobHarness{t: t, c: c}
	requestRun(t, h, "aaaaa00000")
	requestRun(t, h, "bbbbb11111")

	// Act
	r := &JobReconciler{Client: c, Config: jobTestConfig(), Now: func() time.Time { return fixedNow }}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testJobName})

	// Assert: the error is reported, the good run started, the bad request stays for a retry, the status is fresh
	require.Error(t, err)
	require.True(t, h.exists(&batchv1.Job{}, paasv1beta1.JobRunName(testJobName, "bbbbb11111")))
	require.Equal(t, []string{"aaaaa00000"}, paasv1beta1.JobRunRequests(h.job().Annotations))
	_, status := h.ready()
	require.Equal(t, metav1.ConditionTrue, status)
}

func TestJobReconciler_aJobDeletedWhileItsRunWasStartingIsNotAnError(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(testJob(nil), imageBuild()).
		WithStatusSubresource(&paasv1beta1.Job{}).
		WithInterceptorFuncs(interceptor.Funcs{Patch: func(_ context.Context, _ client.WithWatch, obj client.Object, _ client.Patch, _ ...client.PatchOption) error {
			return apierrors.NewNotFound(schema.GroupResource{Group: "paas.dev", Resource: "jobs"}, obj.GetName())
		}}).Build()
	h := &jobHarness{t: t, c: c}
	requestRun(t, h, testRunID)

	r := &JobReconciler{Client: c, Config: jobTestConfig(), Now: func() time.Time { return fixedNow }}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testJobName})

	require.NoError(t, err)
}

func TestJobReconciler_ignoresAJobThatNoLongerExists(t *testing.T) {
	h := newJobHarness(t)

	h.reconcile()
}

// requireWorkloadIdentity asserts a run's Pod spec carries the Job's Workload
// Identity: its own ServiceAccount, no ambient token, only the platform-audience
// projected token, and the variables that say where to exchange it (ADR-0085, ADR-0063).
func requireWorkloadIdentity(t *testing.T, spec corev1.PodSpec) {
	t.Helper()
	require.Equal(t, testJobName, spec.ServiceAccountName)
	require.False(t, *spec.AutomountServiceAccountToken)
	require.Len(t, spec.Volumes, 1)
	src := spec.Volumes[0].Projected.Sources
	require.Len(t, src, 1)
	require.Equal(t, testAudience, src[0].ServiceAccountToken.Audience)
	require.Equal(t, int64(workloadTokenExpirationSeconds), *src[0].ServiceAccountToken.ExpirationSeconds)
	c := spec.Containers[0]
	require.Equal(t, []corev1.VolumeMount{{Name: spec.Volumes[0].Name, MountPath: workloadTokenMountPath, ReadOnly: true}}, c.VolumeMounts)
	require.Contains(t, c.Env, corev1.EnvVar{Name: envAPIURL, Value: testJobGatewayURL})
	require.Contains(t, c.Env, corev1.EnvVar{Name: envProjectID, Value: "p1"})
	require.Contains(t, c.Env, corev1.EnvVar{Name: envEnvironmentID, Value: "e1"})
}

func TestJobReconciler_scheduledRunsHoldTheJobsWorkloadIdentity(t *testing.T) {
	// Arrange
	h := newJobHarness(t, testJob(func(s *paasv1beta1.JobSpec) { s.Schedule = "0 * * * *" }), imageBuild())

	// Act
	h.reconcile()

	// Assert
	var cj batchv1.CronJob
	require.True(t, h.exists(&cj, testJobName))
	requireWorkloadIdentity(t, cj.Spec.JobTemplate.Spec.Template.Spec)
}

func TestJobReconciler_manualRunsHoldTheJobsWorkloadIdentity(t *testing.T) {
	// Arrange
	h := newJobHarness(t, testJob(nil), imageBuild())
	requestRun(t, h, testRunID)

	// Act
	h.reconcile()

	// Assert
	var run batchv1.Job
	require.True(t, h.exists(&run, paasv1beta1.JobRunName(testJobName, testRunID)))
	requireWorkloadIdentity(t, run.Spec.Template.Spec)
}

func TestJobReconciler_createsAnUnprivilegedServiceAccountOwnedByTheJob(t *testing.T) {
	// Arrange
	h := newJobHarness(t, testJob(nil), imageBuild())

	// Act
	h.reconcile()

	// Assert: it exists before any run, even a manual-only Job with nothing requested yet,
	// so the binding's subject is already valid when a run's Pod starts
	var sa corev1.ServiceAccount
	require.True(t, h.exists(&sa, testJobName))
	require.False(t, *sa.AutomountServiceAccountToken)
	require.Len(t, sa.OwnerReferences, 1)
	require.Equal(t, "Job", sa.OwnerReferences[0].Kind)
	require.True(t, *sa.OwnerReferences[0].Controller)
	require.Equal(t, paasv1beta1.WorkloadKindJob, sa.Labels[paasv1beta1.LabelWorkloadKind])
}

func TestJobReconciler_reconcilingTwiceKeepsTheServiceAccount(t *testing.T) {
	// Arrange
	h := newJobHarness(t, testJob(nil), imageBuild())
	h.reconcile()

	// Act
	h.reconcile()

	// Assert
	require.True(t, h.exists(&corev1.ServiceAccount{}, testJobName))
}

func jobWithMounts(mounts ...paasv1beta1.VolumeMount) *paasv1beta1.Job {
	return testJob(func(s *paasv1beta1.JobSpec) { s.Volumes = mounts })
}

func TestBuildJobRunSpec_withoutVolumesAddsNoVolumeFields(t *testing.T) {
	spec := buildJobRunSpec(testJob(nil), paasv1beta1.JobTriggerManual, testImage, "aud", testGatewayURL, nil)

	require.Nil(t, spec.Template.Spec.SecurityContext.FSGroup)
	require.Len(t, spec.Template.Spec.Volumes, 1, "only the workload identity token")
}

func TestBuildJobRunSpec_mountsEachVolumeAndGivesTheContainerAWritableGroup(t *testing.T) {
	// Arrange
	job := jobWithMounts(paasv1beta1.VolumeMount{VolumeRef: "vol-aaaaaaaaaa", MountPath: "/data"})

	// Act
	spec := buildJobRunSpec(job, paasv1beta1.JobTriggerManual, testImage, "aud", testGatewayURL, nil)

	// Assert
	pod := spec.Template.Spec
	var claims []string
	for _, v := range pod.Volumes {
		if v.PersistentVolumeClaim != nil {
			claims = append(claims, v.Name+"="+v.PersistentVolumeClaim.ClaimName)
		}
	}
	require.Equal(t, []string{"vol-aaaaaaaaaa=vol-aaaaaaaaaa"}, claims)
	var paths []string
	for _, m := range pod.Containers[0].VolumeMounts {
		paths = append(paths, m.MountPath)
	}
	require.Contains(t, paths, "/data")
	require.Equal(t, int64(volumeFSGroup), *pod.SecurityContext.FSGroup)
	require.Nil(t, spec.Parallelism, "one Pod at a time is the batch default")
}

func TestBuildCronJob_aScheduledJobWithAVolumeNeverRunsTwoRunsAtOnce(t *testing.T) {
	// A ReadWriteOnce volume has one holder, so overlapping runs are skipped.
	job := testJob(func(s *paasv1beta1.JobSpec) {
		s.Schedule = "*/5 * * * *"
		s.ConcurrencyPolicy = paasv1beta1.JobConcurrencyAllow
		s.Volumes = []paasv1beta1.VolumeMount{{VolumeRef: "vol-aaaaaaaaaa", MountPath: "/data"}}
	})

	cj := buildCronJob(job, testImage, "aud", testGatewayURL, nil)

	require.Equal(t, batchv1.ForbidConcurrent, cj.Spec.ConcurrencyPolicy)
}
