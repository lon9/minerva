package build_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/build"
)

type fakeStorageClient struct {
	mu          sync.Mutex
	ensureReqs  []*storagev1.EnsureSystemBucketRequest
	ensureErr   error
	credReqs    []*storagev1.GetSystemBucketCredentialsRequest
	credErr     error
	bucketName  string
	ensureCalls int
}

func (f *fakeStorageClient) EnsureSystemBucket(_ context.Context, in *storagev1.EnsureSystemBucketRequest, _ ...grpc.CallOption) (*storagev1.EnsureSystemBucketResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureCalls++
	f.ensureReqs = append(f.ensureReqs, in)
	if f.ensureErr != nil {
		return nil, f.ensureErr
	}
	return &storagev1.EnsureSystemBucketResponse{BucketName: f.bucketName}, nil
}

func (f *fakeStorageClient) GetSystemBucketCredentials(_ context.Context, in *storagev1.GetSystemBucketCredentialsRequest, _ ...grpc.CallOption) (*storagev1.GetStorageCredentialsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.credReqs = append(f.credReqs, in)
	if f.credErr != nil {
		return nil, f.credErr
	}
	return &storagev1.GetStorageCredentialsResponse{
		AccessKeyId: "AKIA", SecretAccessKey: "secret", SessionToken: "tok",
		ExpireTime: timestamppb.New(time.Now().Add(time.Hour)), PhysicalBucket: f.bucketName,
	}, nil
}

type s3Request struct {
	method, path, token string
	body                []byte
}

type fakeS3 struct {
	mu       sync.Mutex
	requests []s3Request
	status   int
	body     []byte
	server   *httptest.Server
}

func newFakeS3(t *testing.T) *fakeS3 {
	t.Helper()
	f := &fakeS3{status: http.StatusOK}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests = append(f.requests, s3Request{r.Method, r.URL.Path, r.Header.Get("X-Amz-Security-Token"), body})
		w.WriteHeader(f.status)
		_, _ = w.Write(f.body)
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeS3) last() s3Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[len(f.requests)-1]
}

func newTestLogStore(t *testing.T, storage *fakeStorageClient, s3 *fakeS3) *build.S3LogStore {
	t.Helper()
	return build.NewS3LogStore(storage, s3.server.URL)
}

func TestS3LogStore_putEnsuresBucketOnceAndUploadsWithScopedCredentials(t *testing.T) {
	storage := &fakeStorageClient{bucketName: "sys-build-logs"}
	s3 := newFakeS3(t)
	store := newTestLogStore(t, storage, s3)

	ref, err := store.Put(context.Background(), "ns/b-1.log", []byte("hello"))
	require.NoError(t, err)
	_, err = store.Put(context.Background(), "ns/b-2.log", []byte("again"))
	require.NoError(t, err)

	require.Equal(t, "s3://sys-build-logs/ns/b-1.log", ref)
	require.Equal(t, 1, storage.ensureCalls, "bucket is ensured once, not per Put")
	require.Equal(t, "logs", storage.ensureReqs[0].GetPurpose())
	require.False(t, storage.ensureReqs[0].GetVersioningEnabled())
	require.Equal(t, "logs", storage.credReqs[0].GetPurpose())
	require.Equal(t, []storagev1.DataAccess{storagev1.DataAccess_DATA_ACCESS_WRITE}, storage.credReqs[0].GetAccesses())
	got := s3.last()
	require.Equal(t, http.MethodPut, got.method)
	require.Equal(t, "/sys-build-logs/ns/b-2.log", got.path)
	require.Equal(t, "tok", got.token)
	require.Equal(t, []byte("again"), got.body)
}

func TestS3LogStore_deleteRequestsDeleteAccessAndRemovesObject(t *testing.T) {
	storage := &fakeStorageClient{bucketName: "sys-build-logs"}
	s3 := newFakeS3(t)
	s3.status = http.StatusNoContent
	store := newTestLogStore(t, storage, s3)

	require.NoError(t, store.Delete(context.Background(), "ns/b-1.log"))

	require.Equal(t, []storagev1.DataAccess{storagev1.DataAccess_DATA_ACCESS_DELETE}, storage.credReqs[0].GetAccesses())
	got := s3.last()
	require.Equal(t, http.MethodDelete, got.method)
	require.Equal(t, "/sys-build-logs/ns/b-1.log", got.path)
}

func TestS3LogStore_ensureFailureIsRetriedOnNextPut(t *testing.T) {
	storage := &fakeStorageClient{bucketName: "sys-build-logs", ensureErr: errors.New("storage down")}
	s3 := newFakeS3(t)
	store := newTestLogStore(t, storage, s3)

	_, err := store.Put(context.Background(), "k", []byte("x"))
	require.Error(t, err)
	storage.ensureErr = nil
	_, err = store.Put(context.Background(), "k", []byte("x"))

	require.NoError(t, err)
	require.Equal(t, 2, storage.ensureCalls)
}

func TestS3LogStore_credentialFailureIsReturned(t *testing.T) {
	storage := &fakeStorageClient{bucketName: "sys-build-logs", credErr: errors.New("no creds")}
	store := newTestLogStore(t, storage, newFakeS3(t))

	_, err := store.Put(context.Background(), "k", []byte("x"))

	require.ErrorContains(t, err, "no creds")
}

func TestS3LogStore_uploadFailureIsReturned(t *testing.T) {
	storage := &fakeStorageClient{bucketName: "sys-build-logs"}
	s3 := newFakeS3(t)
	s3.status = http.StatusForbidden
	store := newTestLogStore(t, storage, s3)

	_, err := store.Put(context.Background(), "k", []byte("x"))

	require.Error(t, err)
}

func TestS3LogStore_getReadsObjectWithReadOnlyCredentials(t *testing.T) {
	storage := &fakeStorageClient{bucketName: "sys-build-logs"}
	s3 := newFakeS3(t)
	s3.body = []byte("==> build <==\nok\n")
	store := newTestLogStore(t, storage, s3)

	data, err := store.Get(context.Background(), "ns/b-1.log")

	require.NoError(t, err)
	require.Equal(t, []byte("==> build <==\nok\n"), data)
	require.Equal(t, []storagev1.DataAccess{storagev1.DataAccess_DATA_ACCESS_READ}, storage.credReqs[0].GetAccesses())
	got := s3.last()
	require.Equal(t, http.MethodGet, got.method)
	require.Equal(t, "/sys-build-logs/ns/b-1.log", got.path)
}

func TestS3LogStore_getReportsMissingObjectAsErrLogNotFound(t *testing.T) {
	storage := &fakeStorageClient{bucketName: "sys-build-logs"}
	s3 := newFakeS3(t)
	s3.status = http.StatusNotFound
	s3.body = []byte(`<Error><Code>NoSuchKey</Code></Error>`)
	store := newTestLogStore(t, storage, s3)

	_, err := store.Get(context.Background(), "ns/gone.log")

	require.ErrorIs(t, err, build.ErrLogNotFound)
}

func TestS3LogStore_getReturnsOtherStoreFailures(t *testing.T) {
	storage := &fakeStorageClient{bucketName: "sys-build-logs"}
	s3 := newFakeS3(t)
	s3.status = http.StatusForbidden
	store := newTestLogStore(t, storage, s3)

	_, err := store.Get(context.Background(), "k")

	require.Error(t, err)
	require.NotErrorIs(t, err, build.ErrLogNotFound)
}

func TestS3LogStore_getReportsMissingBucketAsErrLogNotFound(t *testing.T) {
	storage := &fakeStorageClient{bucketName: "sys-build-logs"}
	s3 := newFakeS3(t)
	s3.status = http.StatusNotFound
	s3.body = []byte(`<Error><Code>NoSuchBucket</Code></Error>`)
	store := newTestLogStore(t, storage, s3)

	_, err := store.Get(context.Background(), "ns/b.log")

	require.ErrorIs(t, err, build.ErrLogNotFound)
}

func TestS3LogStore_deleteTreatsMissingBucketAsAlreadyDeleted(t *testing.T) {
	// Arrange: nothing was ever archived, so the bucket (created on first Put)
	// does not exist; a Build's finalizer must not stall on that.
	storage := &fakeStorageClient{bucketName: "sys-build-logs"}
	s3 := newFakeS3(t)
	s3.status = http.StatusNotFound
	s3.body = []byte(`<Error><Code>NoSuchBucket</Code></Error>`)
	store := newTestLogStore(t, storage, s3)

	// Act
	err := store.Delete(context.Background(), "ns/b.log")

	// Assert
	require.NoError(t, err)
}

func TestS3LogStore_deleteReturnsOtherStoreFailures(t *testing.T) {
	storage := &fakeStorageClient{bucketName: "sys-build-logs"}
	s3 := newFakeS3(t)
	s3.status = http.StatusForbidden
	s3.body = []byte(`<Error><Code>AccessDenied</Code></Error>`)
	store := newTestLogStore(t, storage, s3)

	err := store.Delete(context.Background(), "ns/b.log")

	require.Error(t, err)
}
