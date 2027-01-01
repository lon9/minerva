package e2e

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/storage"
	"github.com/lon9/minerva/services/storage/seaweedfs"
	"github.com/lon9/minerva/services/storage/seaweedfs/seaweedfstest"
)

// singleCell resolves the one registered cell name to its client, the way
// storage.CellClients does for a StorageCell and its Secret.
type singleCell struct {
	name   string
	client storage.CellClient
}

func (s singleCell) Get(_ context.Context, name string) (storage.CellClient, error) {
	if name != s.name {
		return storage.CellClient{}, storage.ErrCellNotFound
	}
	return s.client, nil
}

func newSeparatedCellClient(t *testing.T, endpoint string) storage.CellClient {
	t.Helper()
	backend, err := seaweedfs.NewS3Backend(seaweedfs.Config{
		Endpoint: endpoint, AccessKey: seaweedfstest.AdminAccessKey, SecretKey: seaweedfstest.AdminSecretKey,
	})
	require.NoError(t, err)
	issuer, err := seaweedfs.NewSTSIssuer(seaweedfs.STSConfig{
		Endpoint: endpoint, AccessKey: seaweedfstest.AdminAccessKey, SecretKey: seaweedfstest.AdminSecretKey, RoleARN: seaweedfstest.RoleARN,
	})
	require.NoError(t, err)
	return storage.CellClient{Backend: backend, Issuer: issuer, PublicS3Endpoint: endpoint}
}

func s3ClientWith(endpoint, accessKey, secretKey, sessionToken string) *s3.Client {
	return s3.New(s3.Options{
		BaseEndpoint: aws.String(endpoint),
		Region:       "us-east-1",
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider(accessKey, secretKey, sessionToken),
	})
}

// TestStorageCellSeparation_BucketLivesOnlyInTheCellsSeaweedFS runs the
// separated Storage configuration end to end: the `default` StorageCell points
// at one SeaweedFS (as if it ran in its own cluster) while another SeaweedFS
// stays unused. A Bucket is provisioned by the real reconciler, credentials
// come from the cell's STS, and the tenant reads and writes through the
// endpoint the credentials name.
func TestStorageCellSeparation_BucketLivesOnlyInTheCellsSeaweedFS(t *testing.T) {
	// Arrange
	ctx := context.Background()
	cellEndpoint := seaweedfstest.StartSTS(t)
	unusedEndpoint := seaweedfstest.StartSTS(t)
	cells := singleCell{name: paasv1beta1.DefaultStorageCell, client: newSeparatedCellClient(t, cellEndpoint)}

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	defaultCell := &paasv1beta1.StorageCell{}
	defaultCell.Name = paasv1beta1.DefaultStorageCell
	defaultCell.Spec.State = paasv1beta1.StorageCellActive
	defaultCell.Spec.Weight = 1
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(defaultCell).
		WithStatusSubresource(&paasv1beta1.Bucket{}).Build()

	const projectID = "11111111-2222-4333-8444-555555555555"
	svc := storage.NewService(kube, storage.WithCells(cells))
	created, err := svc.CreateBucket(ctx, projectID, "assets", "", nil, "")
	require.NoError(t, err)

	// The fake API server assigns no UID; the physical bucket name is derived from it.
	created.UID = types.UID("0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d")
	require.NoError(t, kube.Update(ctx, created))

	reconciler := &storage.BucketReconciler{Client: kube, Cells: cells, Now: time.Now}
	req := reconcile.Request{NamespacedName: types.NamespacedName{Namespace: created.Namespace, Name: created.Name}}

	// Act: the first pass adds the finalizer, the second provisions.
	for range 2 {
		_, err = reconciler.Reconcile(ctx, req)
		require.NoError(t, err)
	}
	var bucket paasv1beta1.Bucket
	require.NoError(t, kube.Get(ctx, client.ObjectKeyFromObject(created), &bucket))
	creds, err := svc.GetStorageCredentials(ctx, projectID, "assets",
		[]storage.DataAccess{storage.DataAccessRead, storage.DataAccessWrite})
	require.NoError(t, err)

	// Assert: the Bucket is placed in the cell and the credentials point at it.
	require.Equal(t, paasv1beta1.DefaultStorageCell, bucket.Status.Cell)
	require.NotEmpty(t, bucket.Status.PhysicalName)
	require.Equal(t, cellEndpoint, creds.S3Endpoint)
	require.Equal(t, bucket.Status.PhysicalName, creds.PhysicalBucket)

	t.Run("the tenant writes and reads through the cell's endpoint", func(t *testing.T) {
		tenant := s3ClientWith(creds.S3Endpoint, creds.AccessKeyID, creds.SecretAccessKey, creds.SessionToken)
		_, err := tenant.PutObject(ctx, &s3.PutObjectInput{
			Bucket: aws.String(creds.PhysicalBucket), Key: aws.String("hello.txt"), Body: bytes.NewReader([]byte("separated")),
		})
		require.NoError(t, err)

		out, err := tenant.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(creds.PhysicalBucket), Key: aws.String("hello.txt")})
		require.NoError(t, err)
		defer out.Body.Close()
		body, err := io.ReadAll(out.Body)
		require.NoError(t, err)
		require.Equal(t, "separated", string(body))
	})

	t.Run("the physical bucket exists in the cell and nowhere else", func(t *testing.T) {
		bucketNames := func(endpoint string) []string {
			admin := s3ClientWith(endpoint, seaweedfstest.AdminAccessKey, seaweedfstest.AdminSecretKey, "")
			out, err := admin.ListBuckets(ctx, &s3.ListBucketsInput{})
			require.NoError(t, err)
			var names []string
			for _, b := range out.Buckets {
				names = append(names, aws.ToString(b.Name))
			}
			return names
		}

		require.Contains(t, bucketNames(cellEndpoint), creds.PhysicalBucket)
		require.NotContains(t, bucketNames(unusedEndpoint), creds.PhysicalBucket)
	})

	t.Run("the cell's credentials are rejected by another SeaweedFS", func(t *testing.T) {
		tenant := s3ClientWith(unusedEndpoint, creds.AccessKeyID, creds.SecretAccessKey, creds.SessionToken)

		_, err := tenant.PutObject(ctx, &s3.PutObjectInput{
			Bucket: aws.String(creds.PhysicalBucket), Key: aws.String("x"), Body: bytes.NewReader([]byte("x")),
		})

		require.Error(t, err)
	})
}
