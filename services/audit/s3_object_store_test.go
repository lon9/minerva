package audit

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type fakeWriterGranter struct {
	mu       sync.Mutex
	projects []string
	roles    []string
	err      error
}

func (g *fakeWriterGranter) GrantRoleToServiceGroup(_ context.Context, in *iamv1.GrantRoleToServiceGroupRequest, _ ...grpc.CallOption) (*iamv1.RoleBinding, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.projects = append(g.projects, in.GetProjectId())
	g.roles = append(g.roles, in.GetRoleName())
	if g.err != nil {
		return nil, g.err
	}
	return &iamv1.RoleBinding{}, nil
}

type fakeCredentials struct {
	mu         sync.Mutex
	requests   []*storagev1.GetStorageCredentialsRequest
	err        error
	endpoint   string
	expiration time.Time
}

func (c *fakeCredentials) GetStorageCredentials(_ context.Context, in *storagev1.GetStorageCredentialsRequest, _ ...grpc.CallOption) (*storagev1.GetStorageCredentialsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requests = append(c.requests, in)
	if c.err != nil {
		return nil, c.err
	}
	return &storagev1.GetStorageCredentialsResponse{
		AccessKeyId: "AKIA", SecretAccessKey: "secret", SessionToken: "session-token",
		ExpireTime: timestamppb.New(c.expiration), PhysicalBucket: "physical-bucket", S3Endpoint: c.endpoint,
	}, nil
}

type s3Call struct {
	method, path, token string
	body                []byte
}

type fakeS3Server struct {
	mu     sync.Mutex
	calls  []s3Call
	status int
	server *httptest.Server
}

func newFakeS3Server(t *testing.T) *fakeS3Server {
	t.Helper()
	f := &fakeS3Server{status: http.StatusOK}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, s3Call{r.Method, r.URL.Path, r.Header.Get("X-Amz-Security-Token"), body})
		w.WriteHeader(f.status)
	}))
	t.Cleanup(f.server.Close)
	return f
}

type s3StoreHarness struct {
	granter *fakeWriterGranter
	creds   *fakeCredentials
	s3      *fakeS3Server
	store   *S3ObjectStore
}

func newS3StoreHarness(t *testing.T, endpointInResponse bool) *s3StoreHarness {
	t.Helper()
	h := &s3StoreHarness{
		granter: &fakeWriterGranter{},
		creds:   &fakeCredentials{expiration: time.Now().Add(time.Hour)},
		s3:      newFakeS3Server(t),
	}
	fallback := h.s3.server.URL
	if endpointInResponse {
		h.creds.endpoint = h.s3.server.URL
		fallback = ""
	}
	h.store = NewS3ObjectStore(h.granter, h.creds, fallback)
	return h
}

func TestS3ObjectStore_GrantsTheWriterRoleThenPutsWithWriteOnlyCredentials(t *testing.T) {
	// Arrange
	h := newS3StoreHarness(t, true)

	// Act
	err := h.store.Put(context.Background(), "proj-1", "archive", "audit/2026/10/run-1.ndjson", []byte("line\n"))

	// Assert
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if len(h.granter.projects) != 1 || h.granter.projects[0] != "proj-1" {
		t.Fatalf("role grants for %v, want one for proj-1", h.granter.projects)
	}
	if len(h.granter.roles) != 1 || h.granter.roles[0] != "storage.data.writer" {
		t.Fatalf("granted roles %v, want [storage.data.writer]", h.granter.roles)
	}
	if len(h.creds.requests) != 1 {
		t.Fatalf("credential requests = %d, want 1", len(h.creds.requests))
	}
	req := h.creds.requests[0]
	if req.GetProjectId() != "proj-1" || req.GetBucketName() != "archive" ||
		len(req.GetAccesses()) != 1 || req.GetAccesses()[0] != storagev1.DataAccess_DATA_ACCESS_WRITE {
		t.Fatalf("credential request = %v, want write-only access to proj-1/archive", req)
	}
	if len(h.s3.calls) != 1 {
		t.Fatalf("S3 calls = %d, want 1", len(h.s3.calls))
	}
	call := h.s3.calls[0]
	if call.method != http.MethodPut || call.path != "/physical-bucket/audit/2026/10/run-1.ndjson" || call.token != "session-token" {
		t.Fatalf("S3 call = %+v, want PUT /physical-bucket/<key> with the session token", call)
	}
	if string(call.body) != "line\n" {
		t.Fatalf("S3 body = %q, want the object content", call.body)
	}
}

func TestS3ObjectStore_GrantsOncePerProjectAndReusesUnexpiredCredentials(t *testing.T) {
	// Arrange
	h := newS3StoreHarness(t, true)

	// Act
	for _, key := range []string{"a", "b", "c"} {
		if err := h.store.Put(context.Background(), "proj-1", "archive", key, []byte(key)); err != nil {
			t.Fatalf("Put %s: %v", key, err)
		}
	}

	// Assert
	if len(h.granter.projects) != 1 || len(h.creds.requests) != 1 || len(h.s3.calls) != 3 {
		t.Fatalf("grants=%d credential requests=%d S3 calls=%d, want 1/1/3", len(h.granter.projects), len(h.creds.requests), len(h.s3.calls))
	}
}

func TestS3ObjectStore_RefetchesCredentialsThatAreAboutToExpire(t *testing.T) {
	// Arrange
	h := newS3StoreHarness(t, true)
	h.creds.expiration = time.Now().Add(10 * time.Second)

	// Act
	for _, key := range []string{"a", "b"} {
		if err := h.store.Put(context.Background(), "proj-1", "archive", key, []byte(key)); err != nil {
			t.Fatalf("Put %s: %v", key, err)
		}
	}

	// Assert
	if len(h.creds.requests) != 2 {
		t.Fatalf("credential requests = %d, want a fresh one per Put when expiry is within the refresh margin", len(h.creds.requests))
	}
}

func TestS3ObjectStore_AlreadyGrantedIsSuccess(t *testing.T) {
	// Arrange
	h := newS3StoreHarness(t, true)
	h.granter.err = status.Error(codes.AlreadyExists, "role binding exists")

	// Act
	err := h.store.Put(context.Background(), "proj-1", "archive", "k", []byte("x"))

	// Assert
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
}

func TestS3ObjectStore_AGrantFailureStopsBeforeAnyStorageCall(t *testing.T) {
	// Arrange
	h := newS3StoreHarness(t, true)
	h.granter.err = status.Error(codes.FailedPrecondition, "role not seeded")

	// Act
	err := h.store.Put(context.Background(), "proj-1", "archive", "k", []byte("x"))

	// Assert
	if err == nil {
		t.Fatal("Put succeeded although the role could not be granted")
	}
	if len(h.creds.requests) != 0 || len(h.s3.calls) != 0 {
		t.Fatal("no credentials or S3 call may follow a failed grant")
	}
}

func TestS3ObjectStore_ACredentialsFailureIsReturned(t *testing.T) {
	// Arrange
	h := newS3StoreHarness(t, true)
	h.creds.err = status.Error(codes.PermissionDenied, "no storage.data.write")

	// Act
	err := h.store.Put(context.Background(), "proj-1", "archive", "k", []byte("x"))

	// Assert
	if err == nil || len(h.s3.calls) != 0 {
		t.Fatalf("err = %v with %d S3 calls, want an error and no upload", err, len(h.s3.calls))
	}
}

func TestS3ObjectStore_UsesTheConfiguredEndpointWhenStorageReturnsNone(t *testing.T) {
	// Arrange
	h := newS3StoreHarness(t, false)

	// Act
	err := h.store.Put(context.Background(), "proj-1", "archive", "k", []byte("x"))

	// Assert
	if err != nil || len(h.s3.calls) != 1 {
		t.Fatalf("err = %v with %d S3 calls, want one upload to the fallback endpoint", err, len(h.s3.calls))
	}
}

func TestS3ObjectStore_FailsWithoutAnyEndpoint(t *testing.T) {
	// Arrange
	h := newS3StoreHarness(t, false)
	h.store = NewS3ObjectStore(h.granter, h.creds, "")

	// Act
	err := h.store.Put(context.Background(), "proj-1", "archive", "k", []byte("x"))

	// Assert
	if err == nil {
		t.Fatal("Put succeeded with no S3 endpoint from Storage or configuration")
	}
}

func TestS3ObjectStore_AnS3ErrorIsReturned(t *testing.T) {
	// Arrange
	h := newS3StoreHarness(t, true)
	h.s3.status = http.StatusForbidden

	// Act
	err := h.store.Put(context.Background(), "proj-1", "archive", "k", []byte("x"))

	// Assert
	if err == nil {
		t.Fatal("Put reported success for a 403 from S3")
	}
	if errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancellation: %v", err)
	}
}
