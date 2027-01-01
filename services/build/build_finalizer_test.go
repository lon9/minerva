package build_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

type deleteTagCall struct{ projectID, repository, tag string }

type fakeTagDeleter struct {
	calls []deleteTagCall
	err   error
}

func (f *fakeTagDeleter) DeleteTag(_ context.Context, projectID, repository, tag string) error {
	f.calls = append(f.calls, deleteTagCall{projectID, repository, tag})
	return f.err
}

type finalizerHarness struct {
	deleter *fakeTagDeleter
	leaked  int
	now     time.Time
}

func newFinalizerHarness() *finalizerHarness {
	return &finalizerHarness{deleter: &fakeTagDeleter{}, now: time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)}
}

func (h *finalizerHarness) reconcile(t *testing.T, c client.Client) error {
	t.Helper()
	r := &build.BuildReconciler{
		Client: c, Scheme: c.Scheme(), Config: reconcilerConfig(),
		TagDeleter: h.deleter, Now: func() time.Time { return h.now }, OnCleanupLeaked: func() { h.leaked++ },
	}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})
	return err
}

func deletingBuild(deletedAt time.Time) *paasv1beta1.Build {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Finalizers = []string{build.CleanupFinalizer}
	ts := metav1.NewTime(deletedAt)
	b.DeletionTimestamp = &ts
	return b
}

func buildGone(t *testing.T, c client.Client) bool {
	t.Helper()
	var b paasv1beta1.Build
	err := c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &b)
	return apierrors.IsNotFound(err)
}

func TestBuildFinalizer_addedToGitBuildWhenTagDeleterConfigured(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))

	require.NoError(t, newFinalizerHarness().reconcile(t, c))

	require.Contains(t, getBuild(t, c).Finalizers, build.CleanupFinalizer)
}

func TestBuildFinalizer_notAddedWithoutTagDeleter(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	require.Empty(t, getBuild(t, c).Finalizers)
}

func TestBuildFinalizer_notAddedForExistingImageBuild(t *testing.T) {
	b := gitBuild("")
	b.Spec.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: "docker.io/library/nginx@" + digest}
	c := reconcilerClient(t, b)

	require.NoError(t, newFinalizerHarness().reconcile(t, c))

	require.Empty(t, getBuild(t, c).Finalizers)
}

func TestBuildFinalizer_deletesOnlyThePushedTagThenReleases(t *testing.T) {
	h := newFinalizerHarness()
	c := reconcilerClient(t, deletingBuild(h.now.Add(-time.Second)))

	require.NoError(t, h.reconcile(t, c))

	require.Equal(t, []deleteTagCall{{projectID: testProject, repository: "web", tag: "build-" + testBuildName}}, h.deleter.calls)
	require.True(t, buildGone(t, c))
	require.Zero(t, h.leaked)
}

func TestBuildFinalizer_retriesWhileWithinTimeout(t *testing.T) {
	h := newFinalizerHarness()
	h.deleter.err = errors.New("registry unavailable")
	c := reconcilerClient(t, deletingBuild(h.now.Add(-time.Minute)))

	require.Error(t, h.reconcile(t, c))

	require.Contains(t, getBuild(t, c).Finalizers, build.CleanupFinalizer)
	require.Zero(t, h.leaked)
}

func TestBuildFinalizer_releasesAndCountsLeakAfterTimeout(t *testing.T) {
	h := newFinalizerHarness()
	h.deleter.err = errors.New("registry unavailable")
	c := reconcilerClient(t, deletingBuild(h.now.Add(-6*time.Minute)))

	require.NoError(t, h.reconcile(t, c))

	require.True(t, buildGone(t, c))
	require.Equal(t, 1, h.leaked)
}

func TestBuildFinalizer_existingImageBuildWithFinalizerIsReleasedWithoutDeletingTag(t *testing.T) {
	h := newFinalizerHarness()
	b := deletingBuild(h.now.Add(-time.Second))
	b.Spec.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: "docker.io/library/nginx@" + digest}
	c := reconcilerClient(t, b)

	require.NoError(t, h.reconcile(t, c))

	require.Empty(t, h.deleter.calls)
	require.True(t, buildGone(t, c))
}
