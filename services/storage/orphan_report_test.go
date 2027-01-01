package storage_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"

	"github.com/lon9/minerva/services/storage"
)

const goneProject = "9c1d2e3f-1111-4222-8333-444455556666"

type missingProjects struct {
	missing []string
	err     error
	asked   []string
}

func (m *missingProjects) FindMissingProjects(_ context.Context, ids []string) ([]string, error) {
	m.asked = append(m.asked, ids...)
	return m.missing, m.err
}

func TestOrphanReporter_ReportsOnlyBucketsOfMissingProjectsAndDeletesNothing(t *testing.T) {
	// Arrange
	c := newClient(t, existingBucket("kept", testProject), existingBucket("left", goneProject), existingBucket("also-left", goneProject))
	finder := &missingProjects{missing: []string{goneProject}}

	// Act
	orphans, err := storage.NewOrphanReporter(c, finder).Find(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{
		storage.NamespaceName(goneProject) + "/also-left",
		storage.NamespaceName(goneProject) + "/left",
	}, orphans)
	slices.Sort(finder.asked)
	require.Equal(t, []string{testProject, goneProject}, finder.asked, "each project is asked about once")
	require.Equal(t, goneProject, getBucketIn(t, c, storage.NamespaceName(goneProject), "left").Spec.ProjectID)
}

func TestOrphanReporter_AFailedLookupIsAnErrorNotZeroOrphans(t *testing.T) {
	c := newClient(t, existingBucket("left", goneProject))

	_, err := storage.NewOrphanReporter(c, &missingProjects{err: errors.New("down")}).Find(context.Background())

	require.ErrorContains(t, err, "down")
}

func TestOrphanReporter_WithoutBucketsAsksNothing(t *testing.T) {
	finder := &missingProjects{err: errors.New("must not be called")}

	orphans, err := storage.NewOrphanReporter(newClient(t), finder).Find(context.Background())

	require.NoError(t, err)
	require.Empty(t, orphans)
}

func getBucketIn(t *testing.T, c client.Client, ns, name string) *paasv1beta1.Bucket {
	t.Helper()
	var b paasv1beta1.Bucket
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, &b))
	return &b
}
