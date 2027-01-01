package devcluster

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/release"
)

const gcWait = 90 * time.Second

func gone(ctx context.Context, c client.Client, obj client.Object) bool {
	err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj)
	return apierrors.IsNotFound(err)
}

// A Release and an Application-linked Build created through the real services
// carry an ownerReference to their Application (ADR-0083), so deleting the
// Application lets the cluster's garbage collector remove both.
func TestApplicationDeletion_GarbageCollectsReleasesAndBuildsMadeByTheServices(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Arrange
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	app := &paasv1beta1.Application{
		Name: workloadid.New(workloadid.Application), Namespace: namespace,
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     projectID,
			paasv1beta1.LabelEnvironmentID: environmentID,
		},
		Spec: paasv1beta1.ApplicationSpec{Name: "gc-check", DisplayName: "gc-check", Kind: paasv1beta1.ApplicationKindWeb},
	}
	require.NoError(t, c.ctrl.Create(ctx, app))

	b, err := build.NewService(c.ctrl).TriggerBuild(ctx, build.TriggerInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name,
		Source: paasv1beta1.BuildSource{
			Type: paasv1beta1.BuildSourceGit,
			Git:  &paasv1beta1.GitSource{URL: "https://git.example.test/acme/web.git", Ref: "main"},
		},
		Builder: paasv1beta1.BuilderBuildKit,
	})
	require.NoError(t, err)
	// Mark the Build done the way build-controller would, without running a real build.
	// The running build-controller also writes this Build's status, so re-read on conflict.
	require.NoError(t, retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := c.ctrl.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
			return err
		}
		b.Status.Phase = paasv1beta1.BuildPhaseSucceeded
		b.Status.ImageRef = "registry.example.test/web@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		return c.ctrl.Status().Update(ctx, b)
	}))

	rel, err := release.NewService(c.ctrl).CreateRelease(ctx, release.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: app.Name, BuildID: b.Name,
		Container: paasv1beta1.ContainerSpec{Port: 8080},
	})
	require.NoError(t, err)

	// Assert (precondition): both objects point at the Application's UID.
	require.Len(t, b.OwnerReferences, 1)
	require.Equal(t, app.UID, b.OwnerReferences[0].UID)
	require.Len(t, rel.OwnerReferences, 1)
	require.Equal(t, app.UID, rel.OwnerReferences[0].UID)

	// Act
	require.NoError(t, c.ctrl.Delete(ctx, app))

	// Assert
	require.Eventually(t, func() bool { return gone(ctx, c.ctrl, rel.DeepCopy()) }, gcWait, time.Second, "Release was not garbage collected")
	// The Build keeps build.CleanupFinalizer until build-controller has deleted its registry
	// tag. This Project is not a real one, so build-controller has no RoleBinding on it and
	// its DeleteTag is refused for good. Garbage collection having asked for the deletion is
	// what is under test; release the finalizer the way the controller would, and the Build goes.
	require.Eventually(t, func() bool {
		var got paasv1beta1.Build
		if err := c.ctrl.Get(ctx, client.ObjectKeyFromObject(b), &got); err != nil {
			return apierrors.IsNotFound(err)
		}
		return !got.DeletionTimestamp.IsZero()
	}, gcWait, time.Second, "Build was not garbage collected")
	require.Eventually(t, func() bool {
		var got paasv1beta1.Build
		if err := c.ctrl.Get(ctx, client.ObjectKeyFromObject(b), &got); err != nil {
			return apierrors.IsNotFound(err)
		}
		got.Finalizers = nil
		return c.ctrl.Update(ctx, &got) == nil
	}, gcWait, time.Second, "Build finalizer was not released")
	require.Eventually(t, func() bool { return gone(ctx, c.ctrl, b.DeepCopy()) }, gcWait, time.Second, "Build did not go away")
}
