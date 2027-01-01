package registry

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type fakeCredentialsClient struct {
	mu       sync.Mutex
	requests []*storagev1.GetSystemBucketCredentialsRequest
	// issue builds the nth response (0-based); a non-nil error fails the call.
	issue func(n int) (*storagev1.GetStorageCredentialsResponse, error)
}

func (f *fakeCredentialsClient) GetSystemBucketCredentials(_ context.Context, in *storagev1.GetSystemBucketCredentialsRequest, _ ...grpc.CallOption) (*storagev1.GetStorageCredentialsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.requests)
	f.requests = append(f.requests, in)
	return f.issue(n)
}

func (f *fakeCredentialsClient) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

var credentialsEpoch = time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)

func credentialsResponse(n int, expiration time.Time) *storagev1.GetStorageCredentialsResponse {
	return &storagev1.GetStorageCredentialsResponse{
		AccessKeyId:     "AKIA" + string(rune('A'+n)),
		SecretAccessKey: "secret-" + string(rune('A'+n)),
		SessionToken:    "token-" + string(rune('A'+n)),
		ExpireTime:      timestamppb.New(expiration),
		PhysicalBucket:  "sys-registry-blobs",
	}
}

// hourlyIssuer hands out credentials valid for an hour from the fake clock,
// the Storage Service's CredentialLifetime (ADR-0092).
func hourlyIssuer(clock *fakeClock) func(int) (*storagev1.GetStorageCredentialsResponse, error) {
	return func(n int) (*storagev1.GetStorageCredentialsResponse, error) {
		return credentialsResponse(n, clock.Now().Add(time.Hour)), nil
	}
}

// failAfterFirst issues one hour-long set, then fails every refresh.
func failAfterFirst(clock *fakeClock) func(int) (*storagev1.GetStorageCredentialsResponse, error) {
	return func(n int) (*storagev1.GetStorageCredentialsResponse, error) {
		if n == 0 {
			return credentialsResponse(n, clock.Now().Add(time.Hour)), nil
		}
		return nil, errors.New("storage unreachable")
	}
}

func newTestCredentialSource(client s3CredentialsClient, clock *fakeClock) *S3CredentialSource {
	return NewS3CredentialSource(client, WithS3CredentialClock(clock.Now))
}

func mustGet(t *testing.T, source *S3CredentialSource) S3Credentials {
	t.Helper()
	got, err := source.Get(context.Background())
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return got
}

func TestS3CredentialSource_Get_RequestsBlobsReadWriteDelete(t *testing.T) {
	// Arrange
	clock := &fakeClock{now: credentialsEpoch}
	client := &fakeCredentialsClient{issue: hourlyIssuer(clock)}
	source := newTestCredentialSource(client, clock)

	// Act
	got := mustGet(t, source)

	// Assert
	req := client.requests[0]
	if req.GetPurpose() != "blobs" {
		t.Errorf("purpose = %q, want blobs", req.GetPurpose())
	}
	want := []storagev1.DataAccess{storagev1.DataAccess_DATA_ACCESS_READ, storagev1.DataAccess_DATA_ACCESS_WRITE, storagev1.DataAccess_DATA_ACCESS_DELETE}
	if len(req.GetAccesses()) != len(want) {
		t.Fatalf("accesses = %v, want %v (delete is for zot GC)", req.GetAccesses(), want)
	}
	for i, a := range want {
		if req.GetAccesses()[i] != a {
			t.Errorf("accesses[%d] = %v, want %v", i, req.GetAccesses()[i], a)
		}
	}
	if got.AccessKeyID != "AKIAA" || got.SecretAccessKey != "secret-A" || got.Token != "token-A" {
		t.Errorf("credentials = %+v, want the first issued set", got)
	}
}

func TestS3CredentialSource_Get_ReusesCredentialsWhileFarFromExpiry(t *testing.T) {
	// Arrange
	clock := &fakeClock{now: credentialsEpoch}
	client := &fakeCredentialsClient{issue: hourlyIssuer(clock)}
	source := newTestCredentialSource(client, clock)
	mustGet(t, source)

	// Act
	clock.now = clock.now.Add(30 * time.Minute)
	got := mustGet(t, source)

	// Assert
	if client.calls() != 1 {
		t.Errorf("Storage calls = %d, want 1: requests must not each hit Storage", client.calls())
	}
	if got.AccessKeyID != "AKIAA" {
		t.Errorf("AccessKeyID = %q, want the cached AKIAA", got.AccessKeyID)
	}
}

func TestS3CredentialSource_Get_RefreshesBeforeTheSDKWouldRefetchInALoop(t *testing.T) {
	// Arrange: the SDK refetches 5 minutes before expiry. If the source kept
	// serving a set until then, the SDK would get a set already inside its
	// window and refetch on every request, so refresh must start earlier.
	clock := &fakeClock{now: credentialsEpoch}
	client := &fakeCredentialsClient{issue: hourlyIssuer(clock)}
	source := newTestCredentialSource(client, clock)
	mustGet(t, source)

	// Act: 8 minutes of validity left
	clock.now = clock.now.Add(52 * time.Minute)
	got := mustGet(t, source)

	// Assert
	if client.calls() != 2 {
		t.Errorf("Storage calls = %d, want 2 (refresh inside the refresh margin)", client.calls())
	}
	if got.AccessKeyID != "AKIAB" {
		t.Errorf("AccessKeyID = %q, want the refreshed AKIAB", got.AccessKeyID)
	}
}

func TestS3CredentialSource_Get_ServesHeldCredentialsWhenRefreshFailsButStillValid(t *testing.T) {
	// Arrange
	clock := &fakeClock{now: credentialsEpoch}
	client := &fakeCredentialsClient{issue: failAfterFirst(clock)}
	source := newTestCredentialSource(client, clock)
	mustGet(t, source)

	// Act: inside the refresh margin but not yet expired
	clock.now = clock.now.Add(55 * time.Minute)
	got := mustGet(t, source)

	// Assert
	if got.AccessKeyID != "AKIAA" {
		t.Errorf("AccessKeyID = %q, want the held AKIAA", got.AccessKeyID)
	}
	if client.calls() != 2 {
		t.Errorf("Storage calls = %d, want 2 (a refresh was attempted)", client.calls())
	}
}

func TestS3CredentialSource_Get_FailsWhenExpiredAndRefreshFails(t *testing.T) {
	// Arrange
	clock := &fakeClock{now: credentialsEpoch}
	client := &fakeCredentialsClient{issue: failAfterFirst(clock)}
	source := newTestCredentialSource(client, clock)
	mustGet(t, source)

	// Act
	clock.now = clock.now.Add(61 * time.Minute)
	_, err := source.Get(context.Background())

	// Assert
	if err == nil {
		t.Fatal("Get returned credentials after they expired and the refresh failed")
	}
}

func TestS3CredentialSource_Get_FailsWithoutAnyCredentialsWhenStorageIsDown(t *testing.T) {
	// Arrange
	clock := &fakeClock{now: credentialsEpoch}
	client := &fakeCredentialsClient{issue: func(int) (*storagev1.GetStorageCredentialsResponse, error) {
		return nil, errors.New("storage unreachable")
	}}
	source := newTestCredentialSource(client, clock)

	// Act
	_, err := source.Get(context.Background())

	// Assert
	if err == nil {
		t.Fatal("Get succeeded with no credentials ever issued")
	}
}

func TestS3CredentialSource_Get_RejectsAnIncompleteResponse(t *testing.T) {
	valid := credentialsEpoch.Add(time.Hour)
	cases := map[string]*storagev1.GetStorageCredentialsResponse{
		"no access key":   {SecretAccessKey: "s", SessionToken: "t", ExpireTime: timestamppb.New(valid)},
		"no secret":       {AccessKeyId: "a", SessionToken: "t", ExpireTime: timestamppb.New(valid)},
		"no token":        {AccessKeyId: "a", SecretAccessKey: "s", ExpireTime: timestamppb.New(valid)},
		"no expiration":   {AccessKeyId: "a", SecretAccessKey: "s", SessionToken: "t"},
		"already expired": {AccessKeyId: "a", SecretAccessKey: "s", SessionToken: "t", ExpireTime: timestamppb.New(credentialsEpoch.Add(-time.Minute))},
	}
	for name, resp := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			clock := &fakeClock{now: credentialsEpoch}
			client := &fakeCredentialsClient{issue: func(int) (*storagev1.GetStorageCredentialsResponse, error) { return resp, nil }}
			source := newTestCredentialSource(client, clock)

			// Act
			_, err := source.Get(context.Background())

			// Assert
			if err == nil {
				t.Error("Get accepted a response the SDK could not sign with")
			}
		})
	}
}

func TestS3CredentialSource_Get_CoalescesConcurrentRefreshes(t *testing.T) {
	// Arrange
	clock := &fakeClock{now: credentialsEpoch}
	client := &fakeCredentialsClient{issue: hourlyIssuer(clock)}
	source := newTestCredentialSource(client, clock)

	// Act
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := source.Get(context.Background()); err != nil {
				t.Errorf("Get: %v", err)
			}
		})
	}
	wg.Wait()

	// Assert
	if client.calls() != 1 {
		t.Errorf("Storage calls = %d, want 1 for 20 concurrent first requests", client.calls())
	}
}

func TestS3CredentialsHandler_ServesECSJSON(t *testing.T) {
	// Arrange
	clock := &fakeClock{now: credentialsEpoch}
	expiration := credentialsEpoch.Add(time.Hour)
	client := &fakeCredentialsClient{issue: func(n int) (*storagev1.GetStorageCredentialsResponse, error) {
		return credentialsResponse(n, expiration), nil
	}}
	handler := NewS3CredentialsHandler(newTestCredentialSource(client, clock), quietLogger())
	rec := httptest.NewRecorder()

	// Act
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/credentials", nil))

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	want := map[string]string{
		"AccessKeyId":     "AKIAA",
		"SecretAccessKey": "secret-A",
		"Token":           "token-A",
		"Expiration":      expiration.Format(time.RFC3339),
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("%s = %q, want %q", k, body[k], v)
		}
	}
}

func TestS3CredentialsHandler_Returns503WithoutLeakingTheCauseWhenUnavailable(t *testing.T) {
	// Arrange
	clock := &fakeClock{now: credentialsEpoch}
	client := &fakeCredentialsClient{issue: func(int) (*storagev1.GetStorageCredentialsResponse, error) {
		return nil, errors.New("dial tcp 10.0.0.7:9000: connection refused")
	}}
	handler := NewS3CredentialsHandler(newTestCredentialSource(client, clock), quietLogger())
	rec := httptest.NewRecorder()

	// Act
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/credentials", nil))

	// Assert
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 so the SDK retries", rec.Code)
	}
	if body := rec.Body.String(); strings.Contains(body, "10.0.0.7") || strings.Contains(body, "refused") {
		t.Errorf("body %q leaks the upstream error", body)
	}
}

func TestS3CredentialsHandler_RejectsNonGET(t *testing.T) {
	// Arrange
	clock := &fakeClock{now: credentialsEpoch}
	client := &fakeCredentialsClient{issue: hourlyIssuer(clock)}
	handler := NewS3CredentialsHandler(newTestCredentialSource(client, clock), quietLogger())
	rec := httptest.NewRecorder()

	// Act
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/credentials", nil))

	// Assert
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
	if client.calls() != 0 {
		t.Error("a rejected request must not call Storage")
	}
}
