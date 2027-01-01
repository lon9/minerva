package storage_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/services/storage"
)

var managedByStackA = map[string]string{managedlabel.Key: "stack-a"}

func TestService_CreateBucket_StoresTheManagedByLabelBesideTheProjectLabel(t *testing.T) {
	c := newClient(t)
	s := storage.NewService(c)

	b, err := s.CreateBucket(context.Background(), testProject, "assets", "", managedByStackA, "")

	require.NoError(t, err)
	require.Equal(t, "stack-a", b.Labels[managedlabel.Key])
	require.Equal(t, testProject, b.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, "stack-a", getBucket(t, c, "assets").Labels[managedlabel.Key])
}

func TestService_CreateBucket_RejectsAnyOtherLabelKeyAndCreatesNothing(t *testing.T) {
	c := newClient(t)
	s := storage.NewService(c)

	_, err := s.CreateBucket(context.Background(), testProject, "assets", "", map[string]string{"team": "x"}, "")

	require.ErrorIs(t, err, storage.ErrInvalidArgument)
	buckets, _, err := s.ListBuckets(context.Background(), testProject, 10, "")
	require.NoError(t, err)
	require.Empty(t, buckets)
}

func TestService_UpdateBucketLabels_SetsAndClearsTheManagedByLabelAndKeepsTheRest(t *testing.T) {
	b := existingBucket("assets", testProject)
	b.Spec.EnvironmentRef = "env-1"
	c := newClient(t, b)
	s := storage.NewService(c)

	labeled, err := s.UpdateBucketLabels(context.Background(), testProject, "assets", managedByStackA, storage.BucketETag(b))
	require.NoError(t, err)
	stored := getBucket(t, c, "assets")
	cleared, err := s.UpdateBucketLabels(context.Background(), testProject, "assets", nil, storage.BucketETag(labeled))
	require.NoError(t, err)

	require.Equal(t, "stack-a", labeled.Labels[managedlabel.Key])
	require.Equal(t, "stack-a", stored.Labels[managedlabel.Key])
	require.Equal(t, testProject, stored.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, "env-1", stored.Spec.EnvironmentRef, "the settings are untouched")
	require.NotContains(t, cleared.Labels, managedlabel.Key)
	require.Equal(t, testProject, cleared.Labels[paasv1beta1.LabelProjectID])
}

func TestService_UpdateBucketLabels_RejectsAnyOtherLabelKeyAndChangesNothing(t *testing.T) {
	c := newClient(t, existingBucket("assets", testProject))

	_, err := storage.NewService(c).UpdateBucketLabels(context.Background(), testProject, "assets", map[string]string{"team": "x"}, unlabeledETag)

	require.ErrorIs(t, err, storage.ErrInvalidArgument)
	require.NotContains(t, getBucket(t, c, "assets").Labels, "team")
}

func TestService_UpdateBucketLabels_OfAnotherProjectsOrUnknownBucketIsNotFound(t *testing.T) {
	c := newClient(t, existingBucket("assets", testProject))
	s := storage.NewService(c)

	_, otherProject := s.UpdateBucketLabels(context.Background(), "99999999-9999-9999-9999-999999999999", "assets", managedByStackA, unlabeledETag)
	_, unknown := s.UpdateBucketLabels(context.Background(), testProject, "nope", managedByStackA, unlabeledETag)

	require.ErrorIs(t, otherProject, storage.ErrBucketNotFound)
	require.ErrorIs(t, unknown, storage.ErrBucketNotFound)
}

func TestService_UpdateBucketLabels_OfABucketBeingDeletedIsNotFound(t *testing.T) {
	b := existingBucket("assets", testProject)
	b.Finalizers = []string{paasv1beta1.BucketFinalizer}
	c := newClient(t, b)
	s := storage.NewService(c)
	require.NoError(t, c.Delete(context.Background(), b))

	_, err := s.UpdateBucketLabels(context.Background(), testProject, "assets", managedByStackA, unlabeledETag)

	require.ErrorIs(t, err, storage.ErrBucketNotFound)
}

func conflictingClient(t *testing.T, failures int, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	left := failures
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).WithInterceptorFuncs(interceptor.Funcs{
		Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if _, ok := obj.(*paasv1beta1.Bucket); ok && left > 0 {
				left--
				return apierrors.NewConflict(schema.GroupResource{Group: "paas.dev", Resource: "buckets"}, obj.GetName(), fmt.Errorf("the object has been modified"))
			}
			return cl.Update(ctx, obj, opts...)
		},
	}).Build()
}

func TestService_UpdateBucketLabels_RetriesAConflictWithTheReconcilersWrite(t *testing.T) {
	c := conflictingClient(t, 1, existingBucket("assets", testProject))

	b, err := storage.NewService(c).UpdateBucketLabels(context.Background(), testProject, "assets", managedByStackA, unlabeledETag)

	require.NoError(t, err)
	require.Equal(t, "stack-a", b.Labels[managedlabel.Key])
}

func TestService_UpdateBucketLabels_ReportsAPersistentConflictAsErrConflict(t *testing.T) {
	c := conflictingClient(t, 100, existingBucket("assets", testProject))

	_, err := storage.NewService(c).UpdateBucketLabels(context.Background(), testProject, "assets", managedByStackA, unlabeledETag)

	require.ErrorIs(t, err, storage.ErrConflict)
}

// unlabeledETag is the etag of a bucket with no managed-by label.
var unlabeledETag = storage.BucketETag(&paasv1beta1.Bucket{})

func TestService_UpdateBucketLabels_RefusesAMissingOrStaleEtag(t *testing.T) {
	c := newClient(t, existingBucket("assets", testProject))
	s := storage.NewService(c)

	_, missing := s.UpdateBucketLabels(context.Background(), testProject, "assets", managedByStackA, "")
	_, err := s.UpdateBucketLabels(context.Background(), testProject, "assets", managedByStackA, unlabeledETag)
	require.NoError(t, err)
	_, stale := s.UpdateBucketLabels(context.Background(), testProject, "assets", nil, unlabeledETag)

	require.ErrorIs(t, missing, etag.ErrRequired)
	require.ErrorIs(t, stale, etag.ErrMismatch)
	require.Equal(t, "stack-a", getBucket(t, c, "assets").Labels[managedlabel.Key])
}
