package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/storage"
)

const testPhysicalName = "bkt-11111111-2222-3333-4444-555555555555"

type fakeIssuer struct {
	policy   string
	duration time.Duration
	calls    int
	creds    storage.Credentials
	err      error
}

func (f *fakeIssuer) AssumeRole(_ context.Context, policy string, d time.Duration) (storage.Credentials, error) {
	f.calls++
	f.policy, f.duration = policy, d
	return f.creds, f.err
}

func readyBucket(name, projectID string) *paasv1beta1.Bucket {
	b := existingBucket(name, projectID)
	b.Status.PhysicalName = testPhysicalName
	return b
}

func newCredentialService(t *testing.T, issuer storage.CredentialIssuer, objs ...client.Object) *storage.Service {
	t.Helper()
	return storage.NewService(newClient(t, objs...), storage.WithCells(staticCells{storage.CellClient{Issuer: issuer, PublicS3Endpoint: "https://s3.example.test"}}))
}

func TestGetStorageCredentials_issuesCredentialsScopedToTheBucket(t *testing.T) {
	// Arrange
	issuer := &fakeIssuer{creds: storage.Credentials{AccessKeyID: "AK", SecretAccessKey: "SK", SessionToken: "ST"}}
	svc := newCredentialService(t, issuer, readyBucket("assets", testProject))

	// Act
	got, err := svc.GetStorageCredentials(context.Background(), testProject, "assets", []storage.DataAccess{storage.DataAccessRead})

	// Assert
	require.NoError(t, err)
	require.Equal(t, "AK", got.AccessKeyID)
	require.Equal(t, testPhysicalName, got.PhysicalBucket)
	require.Equal(t, 1, issuer.calls)
	require.Contains(t, issuer.policy, "arn:aws:s3:::"+testPhysicalName+"/*")
	require.NotContains(t, issuer.policy, "s3:PutObject")
	require.Equal(t, storage.CredentialLifetime, issuer.duration)
}

func TestGetStorageCredentials_rejectsBucketOfAnotherProject(t *testing.T) {
	issuer := &fakeIssuer{}
	other := "99999999-1111-4222-8333-444455556666"
	// The caller's project namespace holds a bucket whose spec names another project.
	b := readyBucket("assets", other)
	b.Namespace = storage.NamespaceName(testProject)
	svc := newCredentialService(t, issuer, b)

	_, err := svc.GetStorageCredentials(context.Background(), testProject, "assets", []storage.DataAccess{storage.DataAccessRead})

	require.ErrorIs(t, err, storage.ErrBucketNotFound)
	require.Zero(t, issuer.calls)
}

func TestGetStorageCredentials_rejectsBucketNotYetProvisioned(t *testing.T) {
	issuer := &fakeIssuer{}
	svc := newCredentialService(t, issuer, existingBucket("assets", testProject))

	_, err := svc.GetStorageCredentials(context.Background(), testProject, "assets", []storage.DataAccess{storage.DataAccessRead})

	require.ErrorIs(t, err, storage.ErrBucketNotReady)
	require.Zero(t, issuer.calls)
}

func TestGetStorageCredentials_rejectsSoftDeletedBucket(t *testing.T) {
	issuer := &fakeIssuer{}
	b := readyBucket("assets", testProject)
	at := metav1.Now()
	b.Spec.DeletionRequestedAt = &at
	svc := newCredentialService(t, issuer, b)

	_, err := svc.GetStorageCredentials(context.Background(), testProject, "assets", []storage.DataAccess{storage.DataAccessRead})

	require.ErrorIs(t, err, storage.ErrBucketNotFound)
	require.Zero(t, issuer.calls)
}

func TestGetStorageCredentials_rejectsEmptyAccessList(t *testing.T) {
	issuer := &fakeIssuer{}
	svc := newCredentialService(t, issuer, readyBucket("assets", testProject))

	_, err := svc.GetStorageCredentials(context.Background(), testProject, "assets", nil)

	require.ErrorIs(t, err, storage.ErrInvalidArgument)
	require.Zero(t, issuer.calls)
}

func TestGetStorageCredentials_failsWhenNoIssuerConfigured(t *testing.T) {
	svc := storage.NewService(newClient(t, readyBucket("assets", testProject)))

	_, err := svc.GetStorageCredentials(context.Background(), testProject, "assets", []storage.DataAccess{storage.DataAccessRead})

	require.ErrorIs(t, err, storage.ErrCredentialsUnavailable)
}

func TestGetStorageCredentials_wrapsIssuerFailure(t *testing.T) {
	issuer := &fakeIssuer{err: errors.New("sts down")}
	svc := newCredentialService(t, issuer, readyBucket("assets", testProject))

	_, err := svc.GetStorageCredentials(context.Background(), testProject, "assets", []storage.DataAccess{storage.DataAccessRead})

	require.ErrorIs(t, err, storage.ErrCredentialsUnavailable)
}

func TestGetStorageCredentials_returnsTheBucketsCellPublicEndpointAndUsesItsIssuer(t *testing.T) {
	// Arrange
	issuerA, issuerB := &fakeIssuer{}, &fakeIssuer{}
	b := readyBucket("assets", testProject)
	b.Status.Cell = "b"
	cells := cellMap{
		"a": {Issuer: issuerA, PublicS3Endpoint: "https://s3-a.example.test"},
		"b": {Issuer: issuerB, PublicS3Endpoint: "https://s3-b.example.test"},
	}
	svc := storage.NewService(newClient(t, b), storage.WithCells(cells))

	// Act
	got, err := svc.GetStorageCredentials(context.Background(), testProject, "assets", []storage.DataAccess{storage.DataAccessRead})

	// Assert
	require.NoError(t, err)
	require.Equal(t, "https://s3-b.example.test", got.S3Endpoint)
	require.Zero(t, issuerA.calls)
	require.Equal(t, 1, issuerB.calls)
}

func TestGetStorageCredentials_isUnavailableWhenTheBucketsCellIsGone(t *testing.T) {
	b := readyBucket("assets", testProject)
	b.Status.Cell = "gone"
	svc := storage.NewService(newClient(t, b), storage.WithCells(cellMap{}))

	_, err := svc.GetStorageCredentials(context.Background(), testProject, "assets", []storage.DataAccess{storage.DataAccessRead})

	require.ErrorIs(t, err, storage.ErrCredentialsUnavailable)
}
