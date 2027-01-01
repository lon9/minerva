package storage_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/storage"
)

func withFinalizer(b *paasv1beta1.Bucket) *paasv1beta1.Bucket {
	b.Finalizers = []string{paasv1beta1.BucketFinalizer}
	return b
}

func TestPurgeProjectBuckets_deletesEveryBucketOfTheProject(t *testing.T) {
	// Arrange
	c := newClient(t, existingBucket("a", testProject), existingBucket("b", testProject))
	svc := storage.NewService(c)

	// Act
	remaining, err := svc.PurgeProjectBuckets(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Zero(t, remaining)
	var list paasv1beta1.BucketList
	require.NoError(t, c.List(context.Background(), &list, client.InNamespace(testNS)))
	require.Empty(t, list.Items)
}

func TestPurgeProjectBuckets_reportsBucketsHeldByTheFinalizerAsRemaining(t *testing.T) {
	// Arrange: storage-controller still has to purge them from SeaweedFS
	c := newClient(t, withFinalizer(existingBucket("a", testProject)), existingBucket("b", testProject))
	svc := storage.NewService(c)

	// Act
	remaining, err := svc.PurgeProjectBuckets(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Equal(t, 1, remaining)
	require.NotNil(t, getBucket(t, c, "a").DeletionTimestamp, "deletion is requested immediately, without the soft-delete grace period")
}

func TestPurgeProjectBuckets_isIdempotent(t *testing.T) {
	// Arrange
	c := newClient(t, withFinalizer(existingBucket("a", testProject)))
	svc := storage.NewService(c)
	_, err := svc.PurgeProjectBuckets(context.Background(), testProject)
	require.NoError(t, err)

	// Act
	remaining, err := svc.PurgeProjectBuckets(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Equal(t, 1, remaining)
}

func TestPurgeProjectBuckets_leavesAnotherProjectsBucketsAlone(t *testing.T) {
	// Arrange
	const other = "9999e4c3a-1111-4222-8333-444455556666"
	c := newClient(t, existingBucket("a", testProject), existingBucket("a", other))
	svc := storage.NewService(c)

	// Act
	_, err := svc.PurgeProjectBuckets(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	var kept paasv1beta1.Bucket
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: storage.NamespaceName(other), Name: "a"}, &kept))
}

func TestPurgeProjectBuckets_withNoBucketsIsDone(t *testing.T) {
	// Arrange: the storage Namespace is created lazily, so it may not exist
	svc := storage.NewService(newClient(t))

	// Act
	remaining, err := svc.PurgeProjectBuckets(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Zero(t, remaining)
}

func TestPurgeProjectBuckets_rejectsInvalidProjectID(t *testing.T) {
	svc := storage.NewService(newClient(t))

	_, err := svc.PurgeProjectBuckets(context.Background(), "../kube-system")

	require.Error(t, err)
}

type fakeProjectBucketPurger struct {
	remaining  int
	err        error
	gotProject []string
}

func (f *fakeProjectBucketPurger) PurgeProjectBuckets(_ context.Context, projectID string) (int, error) {
	f.gotProject = append(f.gotProject, projectID)
	return f.remaining, f.err
}

func trustedDeleteRequest(projectID string) *serviceoperatorv1.OnProjectDeletedRequest {
	req := &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: projectID}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "project-service-sa")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func TestOnProjectDeleted_reportsStatusFromTheRemainingBucketCount(t *testing.T) {
	tests := []struct {
		name      string
		remaining int
		err       error
		want      serviceoperatorv1.OnProjectDeletedResponse_Status
	}{
		{"nothing left", 0, nil, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE},
		{"controller still purging", 2, nil, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS},
		{"kube error", 0, errors.New("apiserver down"), serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			purger := &fakeProjectBucketPurger{remaining: tc.remaining, err: tc.err}

			resp, err := storage.NewServiceOperatorServer(purger).OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedDeleteRequest("proj-1")))

			require.NoError(t, err, "a failed purge is a STATUS_FAILED response so Project Service retries")
			require.Equal(t, tc.want, resp.GetStatus())
			require.Equal(t, []string{"proj-1"}, purger.gotProject)
			if tc.err != nil {
				require.Contains(t, resp.GetReason(), "apiserver down")
			}
		})
	}
}

func TestOnProjectDeleted_rejectsEmptyProjectID(t *testing.T) {
	purger := &fakeProjectBucketPurger{}

	_, err := storage.NewServiceOperatorServer(purger).OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedDeleteRequest("")))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Empty(t, purger.gotProject)
}

func TestOnProjectDeleted_deniesCallersThatAreNotATrustedSystemService(t *testing.T) {
	purger := &fakeProjectBucketPurger{}
	req := withCaller(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "proj-1"})

	_, err := storage.NewServiceOperatorServer(purger).OnProjectDeleted(connecttest.WithRequest(t, context.Background(), req))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Empty(t, purger.gotProject)
}

func storageNamespace(projectID, ownerProjectID string) *corev1.Namespace {
	return &corev1.Namespace{
		Name:   storage.NamespaceName(projectID),
		Labels: map[string]string{paasv1beta1.LabelProjectID: ownerProjectID}}
}

func namespaceExists(t *testing.T, c client.Client, name string) bool {
	t.Helper()
	err := c.Get(context.Background(), types.NamespacedName{Name: name}, &corev1.Namespace{})
	if apierrors.IsNotFound(err) {
		return false
	}
	require.NoError(t, err)
	return true
}

func TestPurgeProjectBuckets_deletesTheStorageNamespaceOnceNoBucketRemains(t *testing.T) {
	// Arrange
	c := newClient(t, existingBucket("a", testProject), storageNamespace(testProject, testProject))
	svc := storage.NewService(c)

	// Act
	remaining, err := svc.PurgeProjectBuckets(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Zero(t, remaining)
	require.False(t, namespaceExists(t, c, testNS))
}

func TestPurgeProjectBuckets_keepsTheNamespaceWhileABucketIsHeldByItsFinalizer(t *testing.T) {
	c := newClient(t, withFinalizer(existingBucket("a", testProject)), storageNamespace(testProject, testProject))
	svc := storage.NewService(c)

	remaining, err := svc.PurgeProjectBuckets(context.Background(), testProject)

	require.NoError(t, err)
	require.Equal(t, 1, remaining)
	require.True(t, namespaceExists(t, c, testNS))
}

func TestPurgeProjectBuckets_neverDeletesANamespaceBoundToAnotherProject(t *testing.T) {
	c := newClient(t, storageNamespace(testProject, "someone-else"))
	svc := storage.NewService(c)

	_, err := svc.PurgeProjectBuckets(context.Background(), testProject)

	require.NoError(t, err)
	require.True(t, namespaceExists(t, c, testNS))
}

func TestPurgeProjectBuckets_succeedsWhenThereIsNoNamespace(t *testing.T) {
	c := newClient(t)
	svc := storage.NewService(c)

	remaining, err := svc.PurgeProjectBuckets(context.Background(), testProject)

	require.NoError(t, err)
	require.Zero(t, remaining)
}
