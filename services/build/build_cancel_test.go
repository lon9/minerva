package build_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

func TestService_CancelBuild(t *testing.T) {
	const id = "bld-aaaaaaaaaa"
	t.Run("requests the cancellation of an unfinished build", func(t *testing.T) {
		c := newClient(t, environment(testProject, true), existingBuild(id, ""))
		svc := build.NewService(c)

		got, err := svc.CancelBuild(context.Background(), testProject, testEnvID, id)

		require.NoError(t, err)
		require.Equal(t, "true", got.Annotations[paasv1beta1.AnnotationBuildCancelRequested])
		var stored paasv1beta1.Build
		require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: id}, &stored))
		require.Equal(t, "true", stored.Annotations[paasv1beta1.AnnotationBuildCancelRequested])
	})
	t.Run("asking twice is not an error", func(t *testing.T) {
		svc := build.NewService(newClient(t, environment(testProject, true), existingBuild(id, "")))
		_, err := svc.CancelBuild(context.Background(), testProject, testEnvID, id)
		require.NoError(t, err)
		_, err = svc.CancelBuild(context.Background(), testProject, testEnvID, id)
		require.NoError(t, err)
	})
	t.Run("a cancelled build stays cancelled", func(t *testing.T) {
		b := existingBuild(id, "")
		b.Status.Phase = paasv1beta1.BuildPhaseCancelled
		svc := build.NewService(newClient(t, environment(testProject, true), b))
		got, err := svc.CancelBuild(context.Background(), testProject, testEnvID, id)
		require.NoError(t, err)
		require.Equal(t, paasv1beta1.BuildPhaseCancelled, got.Status.Phase)
	})
	for _, phase := range []paasv1beta1.BuildPhase{paasv1beta1.BuildPhaseSucceeded, paasv1beta1.BuildPhaseFailed} {
		t.Run("a "+string(phase)+" build cannot be cancelled", func(t *testing.T) {
			b := existingBuild(id, "")
			b.Status.Phase = phase
			svc := build.NewService(newClient(t, environment(testProject, true), b))
			_, err := svc.CancelBuild(context.Background(), testProject, testEnvID, id)
			require.ErrorIs(t, err, build.ErrBuildFinished)
		})
	}
	t.Run("unknown build is not found", func(t *testing.T) {
		svc := build.NewService(newClient(t, environment(testProject, true)))
		_, err := svc.CancelBuild(context.Background(), testProject, testEnvID, "bld-zzzzzzzzzz")
		require.ErrorIs(t, err, build.ErrBuildNotFound)
	})
	t.Run("another project's environment looks like a missing build", func(t *testing.T) {
		svc := build.NewService(newClient(t, environment(testProject, true), existingBuild(id, "")))
		_, err := svc.CancelBuild(context.Background(), "other", testEnvID, id)
		require.ErrorIs(t, err, build.ErrBuildNotFound)
	})
}

func cancelRequestedBuild(phase paasv1beta1.BuildPhase) *paasv1beta1.Build {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Annotations = map[string]string{paasv1beta1.AnnotationBuildCancelRequested: "true"}
	b.Status.Phase = phase
	return b
}

func TestBuildReconciler_cancelRequestedBeforeThePodExistsEndsCancelledWithoutCreatingOne(t *testing.T) {
	c := reconcilerClient(t, cancelRequestedBuild(""))

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseCancelled, got.Status.Phase)
	require.NotNil(t, got.Status.CompletionTime)
	cond := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildSucceeded)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, "Cancelled", cond.Reason)
	var pods corev1.PodList
	require.NoError(t, c.List(context.Background(), &pods))
	require.Empty(t, pods.Items)
}

func TestBuildReconciler_cancelRequestedWhileRunningDeletesThePod(t *testing.T) {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	c := reconcilerClient(t, b)
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	setPodStatus(t, c, corev1.PodStatus{Phase: corev1.PodRunning})
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	running := getBuild(t, c)
	running.Annotations = map[string]string{paasv1beta1.AnnotationBuildCancelRequested: "true"}
	require.NoError(t, c.Update(context.Background(), running))

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	require.Equal(t, paasv1beta1.BuildPhaseCancelled, getBuild(t, c).Status.Phase)
	var pod corev1.Pod
	err := c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &pod)
	require.True(t, apierrors.IsNotFound(err), "the build pod must be gone, got %v", err)
}

func TestBuildReconciler_cancelRequestOnAFinishedBuildChangesNothing(t *testing.T) {
	for _, phase := range []paasv1beta1.BuildPhase{paasv1beta1.BuildPhaseSucceeded, paasv1beta1.BuildPhaseFailed} {
		t.Run(string(phase), func(t *testing.T) {
			c := reconcilerClient(t, cancelRequestedBuild(phase))

			require.NoError(t, reconcileBuild(t, c, testBuildName))

			require.Equal(t, phase, getBuild(t, c).Status.Phase)
		})
	}
}
