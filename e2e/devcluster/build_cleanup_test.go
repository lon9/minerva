package devcluster

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

const buildTTL = time.Hour

type recordedTag struct{ projectID, repository, tag string }

type recordingTagDeleter struct{ calls []recordedTag }

func (r *recordingTagDeleter) DeleteTag(_ context.Context, projectID, repository, tag string) error {
	r.calls = append(r.calls, recordedTag{projectID, repository, tag})
	return nil
}

func buildCleanupConfig() build.ReconcilerConfig {
	return build.ReconcilerConfig{
		RegistryHost:       "registry.example.test",
		BuildKitImage:      "moby/buildkit:v0.35.2-rootless",
		BuildpacksImage:    "paketobuildpacks/builder-jammy-base:latest",
		BuildpacksRunImage: "index.docker.io/paketobuildpacks/run-jammy-base:latest",
		GitImage:           "alpine/git:v2.56.1",
		PushImage:          "gcr.io/go-containerregistry/crane:debug",
		UnreferencedTTL:    buildTTL,
	}
}

// finishedBuild creates a git Build and marks it Succeeded long enough ago for
// the TTL to have expired, the way the reconciler would after a real run.
func (c *cluster) finishedBuild(ctx context.Context, t *testing.T, projectID, namespace string, mutate ...func(*paasv1beta1.Build)) *paasv1beta1.Build {
	t.Helper()
	b := &paasv1beta1.Build{
		Name: "build-" + uuid.New().String()[:10], Namespace: namespace,
		Labels: map[string]string{paasv1beta1.LabelProjectID: projectID},
		Spec: paasv1beta1.BuildSpec{
			Destination: paasv1beta1.BuildDestination{Repository: "web"},
			Source: paasv1beta1.BuildSource{
				Type: paasv1beta1.BuildSourceGit,
				Git:  &paasv1beta1.GitSource{URL: "https://git.example.test/acme/web.git", Ref: "main"},
			},
			Builder: paasv1beta1.BuilderBuildKit,
		},
	}
	for _, m := range mutate { // spec is immutable once created
		m(b)
	}
	require.NoError(t, c.ctrl.Create(ctx, b))
	// The reconciler under test leaves its finalizer on a Build that survives;
	// without this the Environment's Namespace would hang in Terminating.
	t.Cleanup(func() {
		var left paasv1beta1.Build
		if err := c.ctrl.Get(context.Background(), client.ObjectKeyFromObject(b), &left); err != nil {
			return
		}
		left.Finalizers = nil
		_ = c.ctrl.Update(context.Background(), &left)
		_ = c.ctrl.Delete(context.Background(), &left)
	})
	done := metav1.NewTime(time.Now().Add(-2 * buildTTL))
	b.Status.Phase = paasv1beta1.BuildPhaseSucceeded
	b.Status.CompletionTime = &done
	require.NoError(t, c.ctrl.Status().Update(ctx, b))
	return b
}

func (c *cluster) buildReconciler(deleter build.TagDeleter) *build.BuildReconciler {
	return &build.BuildReconciler{
		Client: c.ctrl, APIReader: c.ctrl, Scheme: c.ctrl.Scheme(),
		Config: buildCleanupConfig(), TagDeleter: deleter,
	}
}

func buildExists(ctx context.Context, t *testing.T, c client.Client, b *paasv1beta1.Build) (*paasv1beta1.Build, bool) {
	t.Helper()
	var got paasv1beta1.Build
	err := c.Get(ctx, client.ObjectKeyFromObject(b), &got)
	if apierrors.IsNotFound(err) {
		return nil, false
	}
	require.NoError(t, err)
	return &got, true
}

// TestBuildTTL_RealAPIServerFinalizerAndReferenceCheck verifies against a real
// kube-apiserver what the fake client cannot: that the cleanup finalizer really
// holds deletion until the pushed tag is removed (ADR-0083), and that the TTL
// sweep keeps a Build a Release still references.
func TestBuildTTL_RealAPIServerFinalizerAndReferenceCheck(t *testing.T) {
	c := connectCluster(t)
	c.requireNoInClusterController(t, "build", "build-controller")
	ctx := context.Background()
	namespace := c.environment(ctx, t)
	projectID := uuid.New().String()

	t.Run("expired unreferenced build is deleted only after its tag is removed", func(t *testing.T) {
		deleter := &recordingTagDeleter{}
		r := c.buildReconciler(deleter)
		b := c.finishedBuild(ctx, t, projectID, namespace)
		req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(b)}

		_, err := r.Reconcile(ctx, req) // adds the finalizer, then the TTL sweep deletes the Build
		require.NoError(t, err)
		held, ok := buildExists(ctx, t, c.ctrl, b)
		require.True(t, ok, "the finalizer must hold the Build until cleanup ran")
		require.NotNil(t, held.DeletionTimestamp)
		require.Contains(t, held.Finalizers, build.CleanupFinalizer)
		require.Empty(t, deleter.calls)

		_, err = r.Reconcile(ctx, req) // finalizing: remove the tag, drop the finalizer
		require.NoError(t, err)
		_, ok = buildExists(ctx, t, c.ctrl, b)
		require.False(t, ok, "the Build must be gone once cleanup succeeded")
		require.Equal(t, []recordedTag{{projectID, "web", "build-" + b.Name}}, deleter.calls)
	})

	t.Run("a build a Release references survives the TTL", func(t *testing.T) {
		deleter := &recordingTagDeleter{}
		r := c.buildReconciler(deleter)
		b := c.finishedBuild(ctx, t, projectID, namespace)
		release := &paasv1beta1.Release{
			Name: "rel-" + uuid.New().String()[:8], Namespace: namespace,
			Spec: paasv1beta1.ReleaseSpec{
				ApplicationRef:  uuid.New().String(),
				BuildRef:        b.Name,
				Container:       paasv1beta1.ContainerSpec{Port: 8080},
				RolloutStrategy: paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutRollingUpdate},
			},
		}
		require.NoError(t, c.ctrl.Create(ctx, release))

		res, err := r.Reconcile(ctx, ctrl.Request{Namespace: b.Namespace, Name: b.Name})
		require.NoError(t, err)
		require.Positive(t, res.RequeueAfter, "a referenced Build is rechecked later, not deleted")
		got, ok := buildExists(ctx, t, c.ctrl, b)
		require.True(t, ok)
		require.Nil(t, got.DeletionTimestamp)
		require.Empty(t, deleter.calls)
	})
	t.Run("cleanup that keeps failing releases the finalizer after the timeout and counts the leak", func(t *testing.T) {
		leaked := 0
		r := c.buildReconciler(failingTagDeleter{})
		r.CleanupTimeout = 2 * time.Second
		r.OnCleanupLeaked = func() { leaked++ }
		b := c.finishedBuild(ctx, t, projectID, namespace)
		req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(b)}
		_, err := r.Reconcile(ctx, req) // finalizer added, TTL sweep deletes the Build
		require.NoError(t, err)

		// Within the timeout the failure is returned for retry and the Build stays Terminating.
		_, err = r.Reconcile(ctx, req)
		require.Error(t, err)
		held, ok := buildExists(ctx, t, c.ctrl, b)
		require.True(t, ok, "the finalizer must keep holding the Build while cleanup may still succeed")
		require.Contains(t, held.Finalizers, build.CleanupFinalizer)
		require.Zero(t, leaked)

		// Past the timeout the finalizer goes anyway: a stuck Namespace is worse than an orphaned tag.
		require.Eventually(t, func() bool {
			_, err := r.Reconcile(ctx, req)
			return err == nil
		}, 30*time.Second, 500*time.Millisecond)
		_, ok = buildExists(ctx, t, c.ctrl, b)
		require.False(t, ok, "the Build must be gone after the timeout even though cleanup never succeeded")
		require.Equal(t, 1, leaked)
	})
}

type failingTagDeleter struct{}

func (failingTagDeleter) DeleteTag(context.Context, string, string, string) error {
	return errors.New("registry-admin unreachable")
}
