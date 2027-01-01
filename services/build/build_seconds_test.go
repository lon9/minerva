package build_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

type meteredBuild struct {
	projectID string
	seconds   float64
}

// reconcileAt reconciles the test Build with a fixed clock and records every
// OnBuildFinished call.
func reconcileAt(t *testing.T, c client.Client, now time.Time, finished *[]meteredBuild) {
	t.Helper()
	r := &build.BuildReconciler{
		Client: c, Scheme: c.Scheme(), Config: reconcilerConfig(),
		Now: func() time.Time { return now },
		OnBuildFinished: func(projectID string, seconds float64) {
			*finished = append(*finished, meteredBuild{projectID, seconds})
		},
	}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})
	require.NoError(t, err)
}

func markRunningSince(t *testing.T, c client.Client, started time.Time) {
	t.Helper()
	b := getBuild(t, c)
	b.Status.Phase = paasv1beta1.BuildPhaseRunning
	ts := metav1.NewTime(started)
	b.Status.StartTime = &ts
	require.NoError(t, c.Status().Update(context.Background(), b))
}

func TestBuildReconciler_reportsBuildSecondsWhenBuildSucceeds(t *testing.T) {
	// Arrange
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	var finished []meteredBuild
	reconcileAt(t, c, now, &finished)
	markRunningSince(t, c, now.Add(-90*time.Second))
	setPodStatus(t, c, pushTerminated("registry.example.test/proj-1/web@"+digest+"\n"))

	// Act
	reconcileAt(t, c, now, &finished)

	// Assert
	require.Equal(t, []meteredBuild{{testProject, 90}}, finished)
}

func TestBuildReconciler_reportsBuildSecondsWhenBuildFails(t *testing.T) {
	// Arrange
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	var finished []meteredBuild
	reconcileAt(t, c, now, &finished)
	markRunningSince(t, c, now.Add(-30*time.Second))
	setPodStatus(t, c, corev1.PodStatus{Phase: corev1.PodFailed})

	// Act
	reconcileAt(t, c, now, &finished)

	// Assert
	require.Equal(t, []meteredBuild{{testProject, 30}}, finished)
}

func TestBuildReconciler_doesNotReportBuildSecondsForAlreadyFinishedBuild(t *testing.T) {
	// Arrange
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	var finished []meteredBuild
	reconcileAt(t, c, now, &finished)
	markRunningSince(t, c, now.Add(-10*time.Second))
	setPodStatus(t, c, pushTerminated("registry.example.test/proj-1/web@"+digest+"\n"))
	reconcileAt(t, c, now, &finished)

	// Act
	reconcileAt(t, c, now.Add(time.Minute), &finished)

	// Assert
	require.Len(t, finished, 1)
}

func TestBuildReconciler_doesNotReportBuildSecondsForExistingImage(t *testing.T) {
	// Arrange: nothing ran, so there is nothing to meter.
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	b := gitBuild("")
	b.Spec.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: "docker.io/library/nginx@" + digest}
	c := reconcilerClient(t, b)
	var finished []meteredBuild

	// Act
	reconcileAt(t, c, now, &finished)

	// Assert
	require.Empty(t, finished)
}
