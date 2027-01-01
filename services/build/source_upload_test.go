package build_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"google.golang.org/grpc"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/build"
)

var (
	testSHA    = strings.Repeat("a1", 32)
	testSource = "0b0f8a3e-6c7d-4a52-9d57-3f1c2f6a9b11." + testSHA
)

type fakeSourceStorage struct {
	ensured, expired int
	lastCreds        *storagev1.GetSystemBucketCredentialsRequest
}

func (f *fakeSourceStorage) EnsureSystemBucket(context.Context, *storagev1.EnsureSystemBucketRequest, ...grpc.CallOption) (*storagev1.EnsureSystemBucketResponse, error) {
	f.ensured++
	return &storagev1.EnsureSystemBucketResponse{BucketName: "sys-build-sources"}, nil
}

func (f *fakeSourceStorage) ExpireSystemBucketPrefix(_ context.Context, in *storagev1.ExpireSystemBucketPrefixRequest, _ ...grpc.CallOption) (*storagev1.ExpireSystemBucketPrefixResponse, error) {
	if in.GetPrefix() != "sources/" || in.GetExpireAfterDays() != 1 {
		panic("unexpected expiry rule")
	}
	f.expired++
	return &storagev1.ExpireSystemBucketPrefixResponse{}, nil
}

func (f *fakeSourceStorage) GetSystemBucketCredentials(_ context.Context, in *storagev1.GetSystemBucketCredentialsRequest, _ ...grpc.CallOption) (*storagev1.GetStorageCredentialsResponse, error) {
	f.lastCreds = in
	return &storagev1.GetStorageCredentialsResponse{
		AccessKeyId: "k", SecretAccessKey: "s", SessionToken: "t",
		PhysicalBucket: "sys-build-sources", S3Endpoint: "https://s3.example.com",
	}, nil
}

func TestSourceStore_UploadURLIsScopedToTheProjectAndTheDeclaredSize(t *testing.T) {
	storage := &fakeSourceStorage{}
	store := build.NewSourceStore(storage)

	got, err := store.UploadURL(context.Background(), "p1", testSource, 1234)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UploadURL(context.Background(), "p1", testSource, 1); err != nil {
		t.Fatal(err)
	}

	u, err := url.Parse(got.URL)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "s3.example.com" || u.Path != "/sys-build-sources/sources/p1/"+testSource+".tar.gz" {
		t.Errorf("url = %s", got.URL)
	}
	if signed := u.Query().Get("X-Amz-SignedHeaders"); !strings.Contains(signed, "content-length") {
		t.Errorf("signed headers = %q: the size cap is not enforced", signed)
	}
	if u.Query().Get("X-Amz-Expires") != "900" {
		t.Errorf("expires = %q", u.Query().Get("X-Amz-Expires"))
	}
	if storage.lastCreds.GetPrefix() != "sources/p1" || len(storage.lastCreds.GetAccesses()) != 1 ||
		storage.lastCreds.GetAccesses()[0] != storagev1.DataAccess_DATA_ACCESS_WRITE {
		t.Errorf("credentials = %v", storage.lastCreds)
	}
	if storage.ensured != 1 || storage.expired != 1 {
		t.Errorf("ensured=%d expired=%d, want the bucket set up once", storage.ensured, storage.expired)
	}
}

func TestSourceStore_DownloadURLReadsOnly(t *testing.T) {
	storage := &fakeSourceStorage{}

	got, err := build.NewSourceStore(storage).DownloadURL(context.Background(), "p1", testSource)

	if err != nil || !strings.Contains(got.URL, "/sources/p1/"+testSource+".tar.gz?") {
		t.Fatalf("url=%q err=%v", got.URL, err)
	}
	if storage.lastCreds.GetAccesses()[0] != storagev1.DataAccess_DATA_ACCESS_READ {
		t.Errorf("credentials = %v", storage.lastCreds)
	}
}

// The reference is tenant input and part of an object key: nothing but the issued shape may pass,
// or a Project could name another Project's upload.
func TestSourceStore_RefusesReferencesItDidNotIssue(t *testing.T) {
	store := build.NewSourceStore(&fakeSourceStorage{})
	for _, ref := range []string{"", "x", "../p2/" + testSource, "p2/" + testSource, testSource + "/", testSource + ".tar.gz", strings.ToUpper(testSource)} {
		if _, err := store.DownloadURL(context.Background(), "p1", ref); err == nil {
			t.Errorf("%q: accepted", ref)
		}
	}
	for _, project := range []string{"", "p1/..", "p1/x", ".."} {
		if _, err := store.DownloadURL(context.Background(), project, testSource); err == nil {
			t.Errorf("project %q: accepted", project)
		}
	}
}
