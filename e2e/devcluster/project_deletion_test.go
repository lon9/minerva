package devcluster

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/storage"
)

const holdFinalizer = "e2e.paas.dev/hold-namespace"

// heldNamespace creates a labelled Namespace carrying a finalizer, so a delete
// leaves it Terminating until release is called (as a slow workload teardown would).
func (c *cluster) heldNamespace(ctx context.Context, t *testing.T, name, projectID string) (release func()) {
	t.Helper()
	ns := &corev1.Namespace{
		Name:       name,
		Labels:     map[string]string{paasv1beta1.LabelProjectID: projectID},
		Finalizers: []string{holdFinalizer}}
	require.NoError(t, c.ctrl.Create(ctx, ns))
	release = func() {
		bg := context.Background()
		var cur corev1.Namespace
		if err := c.ctrl.Get(bg, client.ObjectKey{Name: name}, &cur); err != nil {
			return
		}
		cur.Finalizers = nil
		_ = c.ctrl.Update(bg, &cur)
	}
	t.Cleanup(func() {
		release()
		_ = c.ctrl.Delete(context.Background(), &corev1.Namespace{Name: name})
	})
	return release
}

// The Environment CRD is released before its Namespace finishes terminating, so
// the cascade must keep reporting the project's Namespace as remaining (ADR-0074).
func TestProjectDeletion_EnvironmentCascadeWaitsForTerminatingNamespaces(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Arrange: an env Namespace with no Environment CRD left, stuck Terminating.
	projectID := uuid.New().String()
	name := paasv1beta1.NamespaceName(uuid.New().String())
	release := c.heldNamespace(ctx, t, name, projectID)
	require.NoError(t, c.ctrl.Delete(ctx, &corev1.Namespace{Name: name}))
	deleter := application.NewProjectEnvironmentDeleter(c.ctrl, application.NewEnvironmentDeleter(c.ctrl))

	// Act
	remaining, err := deleter.DeleteProjectEnvironments(ctx, projectID)

	// Assert: still counted while Terminating, zero once it is gone.
	require.NoError(t, err)
	require.Equal(t, 1, remaining)
	release()
	require.Eventually(t, func() bool {
		n, err := deleter.DeleteProjectEnvironments(ctx, projectID)
		return err == nil && n == 0
	}, gcWait, time.Second, "cascade never reached zero after the Namespace was released")
}

// Purging a project's Buckets also removes its storage Namespace, and only that
// project's: a Namespace labelled for someone else is left alone.
func TestProjectDeletion_StoragePurgeDeletesOnlyTheProjectsNamespace(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	svc := storage.NewService(c.ctrl)

	t.Run("own namespace is deleted and counted until gone", func(t *testing.T) {
		// Arrange
		projectID := uuid.New().String()
		release := c.heldNamespace(ctx, t, storage.NamespaceName(projectID), projectID)

		// Act
		remaining, err := svc.PurgeProjectBuckets(ctx, projectID)

		// Assert
		require.NoError(t, err)
		require.Equal(t, 1, remaining)
		release()
		require.Eventually(t, func() bool {
			n, err := svc.PurgeProjectBuckets(ctx, projectID)
			return err == nil && n == 0
		}, gcWait, time.Second)
	})

	t.Run("namespace labelled for another project is untouched", func(t *testing.T) {
		// Arrange
		projectID, other := uuid.New().String(), uuid.New().String()
		c.heldNamespace(ctx, t, storage.NamespaceName(projectID), other)

		// Act
		remaining, err := svc.PurgeProjectBuckets(ctx, projectID)

		// Assert
		require.NoError(t, err)
		require.Zero(t, remaining)
		var ns corev1.Namespace
		require.NoError(t, c.ctrl.Get(ctx, client.ObjectKey{Name: storage.NamespaceName(projectID)}, &ns))
		require.Nil(t, ns.DeletionTimestamp)
	})
}
