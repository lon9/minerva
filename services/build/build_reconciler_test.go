package build_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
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
	"github.com/lon9/minerva/services/build"
)

const digest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func reconcilerClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Build{}, &corev1.Pod{}).Build()
}

func reconcileBuild(t *testing.T, c client.Client, name string) error {
	t.Helper()
	r := &build.BuildReconciler{Client: c, Scheme: c.Scheme(), Config: reconcilerConfig()}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: name})
	return err
}

func getBuild(t *testing.T, c client.Client) *paasv1beta1.Build {
	t.Helper()
	var b paasv1beta1.Build
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &b))
	return &b
}

func setPodStatus(t *testing.T, c client.Client, status corev1.PodStatus) {
	t.Helper()
	var pod corev1.Pod
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &pod))
	pod.Status = status
	require.NoError(t, c.Status().Update(context.Background(), &pod))
}

func pushTerminated(message string) corev1.PodStatus {
	return corev1.PodStatus{
		Phase: corev1.PodSucceeded,
		ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "push",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0, Message: message}},
		}},
	}
}

func TestBuildReconciler_ignoresMissingBuild(t *testing.T) {
	require.NoError(t, reconcileBuild(t, reconcilerClient(t), "build-gone"))
}

func TestBuildReconciler_existingImageSucceedsWithoutPod(t *testing.T) {
	b := gitBuild("")
	b.Spec.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: "docker.io/library/nginx@" + digest}
	c := reconcilerClient(t, b)

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseSucceeded, got.Status.Phase)
	require.Equal(t, "docker.io/library/nginx@"+digest, got.Status.ImageRef)
	require.NotNil(t, got.Status.CompletionTime)
	var pods corev1.PodList
	require.NoError(t, c.List(context.Background(), &pods))
	require.Empty(t, pods.Items)
}

func TestBuildReconciler_tarballFailsAsUnsupportedSource(t *testing.T) {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceTarball, TarballObjectRef: "obj"}
	c := reconcilerClient(t, b)

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseFailed, got.Status.Phase)
	cond := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildSucceeded)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, "SourceUnsupported", cond.Reason)
}

func TestBuildReconciler_createsOwnedPodAndIsIdempotent(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))

	require.NoError(t, reconcileBuild(t, c, testBuildName))
	require.NoError(t, reconcileBuild(t, c, testBuildName))

	var pod corev1.Pod
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &pod))
	require.Len(t, pod.OwnerReferences, 1)
	require.Equal(t, "Build", pod.OwnerReferences[0].Kind)
	require.True(t, *pod.OwnerReferences[0].Controller)
	require.Equal(t, paasv1beta1.BuildPhasePending, getBuild(t, c).Status.Phase)
}

func TestBuildReconciler_runningPodMarksBuildRunning(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	setPodStatus(t, c, corev1.PodStatus{Phase: corev1.PodRunning})

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseRunning, got.Status.Phase)
	require.NotNil(t, got.Status.StartTime)
	require.Nil(t, got.Status.CompletionTime)
}

// The clone and build steps are init containers, so the Pod stays Pending for
// nearly the whole build; only the push container makes it Running.
func TestBuildReconciler_initContainerProgressDecidesRunning(t *testing.T) {
	cases := map[string]struct {
		state corev1.ContainerState
		want  paasv1beta1.BuildPhase
	}{
		"waiting":    {corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}}, paasv1beta1.BuildPhasePending},
		"running":    {corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}, paasv1beta1.BuildPhaseRunning},
		"terminated": {corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{}}, paasv1beta1.BuildPhaseRunning},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
			require.NoError(t, reconcileBuild(t, c, testBuildName))
			setPodStatus(t, c, corev1.PodStatus{
				Phase:                 corev1.PodPending,
				InitContainerStatuses: []corev1.ContainerStatus{{Name: "fetch-source", State: tc.state}},
			})

			require.NoError(t, reconcileBuild(t, c, testBuildName))

			got := getBuild(t, c)
			require.Equal(t, tc.want, got.Status.Phase)
			require.Equal(t, tc.want == paasv1beta1.BuildPhaseRunning, got.Status.StartTime != nil)
		})
	}
}

func TestBuildReconciler_succeededPodRecordsPushedDigest(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	ref := "registry.example.test/proj-1/web@" + digest
	setPodStatus(t, c, pushTerminated(ref+"\n"))

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseSucceeded, got.Status.Phase)
	require.Equal(t, ref, got.Status.ImageRef)
	require.NotNil(t, got.Status.CompletionTime)
	require.True(t, apimeta.IsStatusConditionTrue(got.Status.Conditions, paasv1beta1.ConditionBuildSucceeded))
}

func TestBuildReconciler_succeededPodWithUnexpectedPushMessageFails(t *testing.T) {
	cases := map[string]string{
		"empty":               "",
		"no digest":           "registry.example.test/proj-1/web:latest",
		"another project":     "registry.example.test/proj-2/web@" + digest,
		"another registry":    "evil.example.test/proj-1/web@" + digest,
		"trailing repo chars": "registry.example.test/proj-1/web2@" + digest,
	}
	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
			require.NoError(t, reconcileBuild(t, c, testBuildName))
			setPodStatus(t, c, pushTerminated(msg))

			require.NoError(t, reconcileBuild(t, c, testBuildName))

			got := getBuild(t, c)
			require.Equal(t, paasv1beta1.BuildPhaseFailed, got.Status.Phase)
			require.Empty(t, got.Status.ImageRef)
			require.Equal(t, "PushDigestMissing", apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildSucceeded).Reason)
		})
	}
}

func TestBuildReconciler_deadlineExceededMapsToTimeout(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	setPodStatus(t, c, corev1.PodStatus{Phase: corev1.PodFailed, Reason: "DeadlineExceeded"})

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseFailed, got.Status.Phase)
	require.Equal(t, "Timeout", apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildSucceeded).Reason)
}

func TestBuildReconciler_failedStepReportsWhichContainerFailed(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	setPodStatus(t, c, corev1.PodStatus{
		Phase: corev1.PodFailed,
		InitContainerStatuses: []corev1.ContainerStatus{{
			Name:  "build",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error"}},
		}},
	})

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	got := getBuild(t, c)
	cond := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildSucceeded)
	require.Equal(t, paasv1beta1.BuildPhaseFailed, got.Status.Phase)
	require.Equal(t, "BuildStepFailed", cond.Reason)
	require.Contains(t, cond.Message, "build")
	require.Contains(t, cond.Message, "exit code 1")
}

func TestBuildReconciler_leavesFinishedBuildUntouched(t *testing.T) {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Status.Phase = paasv1beta1.BuildPhaseFailed
	c := reconcilerClient(t, b)

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	var pods corev1.PodList
	require.NoError(t, c.List(context.Background(), &pods))
	require.Empty(t, pods.Items)
}

const quotaRejection = `pods "b" is forbidden: exceeded quota: env-quota, requested: requests.cpu=1, used: requests.cpu=4, limited: requests.cpu=4`

func quotaRejectingClient(t *testing.T, reject *bool, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Build{}, &corev1.Pod{}).
		WithInterceptorFuncs(interceptor.Funcs{
			Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				if _, isPod := obj.(*corev1.Pod); isPod && *reject {
					return apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, obj.GetName(), errors.New(quotaRejection))
				}
				return c.Create(ctx, obj, opts...)
			},
		}).Build()
}

func TestBuildReconciler_quotaRejectedPodKeepsBuildPendingWithQuotaExceededCondition(t *testing.T) {
	// Arrange
	reject := true
	c := quotaRejectingClient(t, &reject, gitBuild(paasv1beta1.BuilderBuildKit))
	r := &build.BuildReconciler{Client: c, Scheme: c.Scheme(), Config: reconcilerConfig()}

	// Act
	res, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})

	// Assert
	require.NoError(t, err)
	require.NotZero(t, res.RequeueAfter)
	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhasePending, got.Status.Phase)
	cond := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildQuotaExceeded)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
	require.Equal(t, "QuotaExceeded", cond.Reason)
	require.Contains(t, cond.Message, "exceeded quota")
}

func TestBuildReconciler_quotaConditionClearsOnceThePodIsCreated(t *testing.T) {
	// Arrange
	reject := true
	c := quotaRejectingClient(t, &reject, gitBuild(paasv1beta1.BuilderBuildKit))
	r := &build.BuildReconciler{Client: c, Scheme: c.Scheme(), Config: reconcilerConfig()}
	req := reconcile.Request{Namespace: testNS, Name: testBuildName}
	_, err := r.Reconcile(context.Background(), req)
	require.NoError(t, err)

	// Act
	reject = false
	_, err = r.Reconcile(context.Background(), req)

	// Assert
	require.NoError(t, err)
	cond := apimeta.FindStatusCondition(getBuild(t, c).Status.Conditions, paasv1beta1.ConditionBuildQuotaExceeded)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
}

func TestBuildReconciler_otherForbiddenPodCreateStillReturnsError(t *testing.T) {
	// Arrange
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(gitBuild(paasv1beta1.BuilderBuildKit)).
		WithStatusSubresource(&paasv1beta1.Build{}).
		WithInterceptorFuncs(interceptor.Funcs{
			Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
				return apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "b", errors.New("rbac denied"))
			},
		}).Build()

	// Act
	err := reconcileBuild(t, c, testBuildName)

	// Assert
	require.Error(t, err)
}

func TestBuildReconciler_statusConflictRequeuesInsteadOfReturningAnError(t *testing.T) {
	// Arrange: the cache handed out a stale Build, so the API server rejects the status write.
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(gitBuild(paasv1beta1.BuilderBuildKit)).
		WithStatusSubresource(&paasv1beta1.Build{}, &corev1.Pod{}).
		WithInterceptorFuncs(interceptor.Funcs{
			SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
				return apierrors.NewConflict(schema.GroupResource{Group: "paas.dev", Resource: "builds"}, testBuildName, errors.New("the object has been modified"))
			},
		}).Build()
	r := &build.BuildReconciler{Client: c, Scheme: c.Scheme(), Config: reconcilerConfig()}

	// Act
	res, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})

	// Assert: a conflict is expected optimistic-locking noise, not a reconcile failure.
	require.NoError(t, err)
	require.NotZero(t, res.RequeueAfter)
}
