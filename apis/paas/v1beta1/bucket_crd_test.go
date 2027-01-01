package v1beta1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newBucket(projectID string) *paasv1beta1.Bucket {
	return &paasv1beta1.Bucket{
		Name: "assets", Namespace: "default",
		Spec: paasv1beta1.BucketSpec{ProjectID: projectID},
	}
}

func TestBucketCRD_acceptsMinimalSpec(t *testing.T) {
	c := startCRDEnvtest(t)

	require.NoError(t, c.Create(context.Background(), newBucket("proj-1")))
}

func TestBucketCRD_rejectsEmptyProjectID(t *testing.T) {
	c := startCRDEnvtest(t)

	require.Error(t, c.Create(context.Background(), newBucket("")))
}

func TestBucketCRD_rejectsProjectIDChange(t *testing.T) {
	c := startCRDEnvtest(t)
	b := newBucket("proj-1")
	require.NoError(t, c.Create(context.Background(), b))

	b.Spec.ProjectID = "proj-2"
	err := c.Update(context.Background(), b)

	require.ErrorContains(t, err, "projectID is immutable")
}

func TestBucketCRD_allowsDeletionRequestedAtToBeSetAndCleared(t *testing.T) {
	c := startCRDEnvtest(t)
	b := newBucket("proj-1")
	require.NoError(t, c.Create(context.Background(), b))

	now := metav1.Now()
	b.Spec.DeletionRequestedAt = &now
	require.NoError(t, c.Update(context.Background(), b))
	b.Spec.DeletionRequestedAt = nil
	require.NoError(t, c.Update(context.Background(), b))
}

func createBucketWithCell(t *testing.T, c client.Client, cell string) *paasv1beta1.Bucket {
	t.Helper()
	b := newBucket("proj-1")
	require.NoError(t, c.Create(context.Background(), b))
	if cell != "" {
		b.Status.Cell = cell
		require.NoError(t, c.Status().Update(context.Background(), b))
	}
	return b
}

func TestBucketCRD_allowsStatusCellToBeSetOnce(t *testing.T) {
	c := startCRDEnvtest(t)

	b := createBucketWithCell(t, c, paasv1beta1.DefaultStorageCell)

	require.Equal(t, paasv1beta1.DefaultStorageCell, b.Status.Cell)
}

func TestBucketCRD_rejectsStatusCellChange(t *testing.T) {
	c := startCRDEnvtest(t)
	b := createBucketWithCell(t, c, paasv1beta1.DefaultStorageCell)

	b.Status.Cell = "other"
	err := c.Status().Update(context.Background(), b)

	require.ErrorContains(t, err, "cell is immutable")
}

func TestBucketCRD_rejectsStatusCellClear(t *testing.T) {
	c := startCRDEnvtest(t)
	b := createBucketWithCell(t, c, paasv1beta1.DefaultStorageCell)

	b.Status.Cell = ""
	err := c.Status().Update(context.Background(), b)

	require.ErrorContains(t, err, "cell is immutable")
}
