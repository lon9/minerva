package storage_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type fakeStorageServer struct {
	storagev1.UnimplementedStorageServiceServer

	created  *storagev1.CreateBucketRequest
	deleted  *storagev1.DeleteBucketRequest
	restored *storagev1.RestoreBucketRequest
	got      *storagev1.GetBucketRequest
	listed   *storagev1.ListBucketsRequest
	getErr   error

	credsReq *storagev1.GetStorageCredentialsRequest
	// s3Endpoint is returned as the credentials' public S3 endpoint.
	s3Endpoint string
	// secret overrides the returned secret access key when set.
	secret string
}

func (f *fakeStorageServer) GetStorageCredentials(_ context.Context, req *storagev1.GetStorageCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
	f.credsReq = req
	return &storagev1.GetStorageCredentialsResponse{AccessKeyId: "AKID", SecretAccessKey: f.secretOr("SECRET"), SessionToken: "TOKEN", PhysicalBucket: "phys-assets", S3Endpoint: f.s3Endpoint}, nil
}

func (f *fakeStorageServer) secretOr(def string) string {
	if f.secret != "" {
		return f.secret
	}
	return def
}

func (f *fakeStorageServer) CreateBucket(_ context.Context, req *storagev1.CreateBucketRequest) (*storagev1.Bucket, error) {
	f.created = req
	return &storagev1.Bucket{ProjectId: req.ProjectId, Name: req.Name}, nil
}

func (f *fakeStorageServer) GetBucket(_ context.Context, req *storagev1.GetBucketRequest) (*storagev1.Bucket, error) {
	f.got = req
	if f.getErr != nil {
		return nil, f.getErr
	}
	return &storagev1.Bucket{ProjectId: req.ProjectId, Name: req.BucketName, PhysicalName: "phys-assets", VersioningEnabled: true}, nil
}

func (f *fakeStorageServer) ListBuckets(_ context.Context, req *storagev1.ListBucketsRequest) (*storagev1.ListBucketsResponse, error) {
	f.listed = req
	return &storagev1.ListBucketsResponse{Buckets: []*storagev1.Bucket{{ProjectId: req.ProjectId, Name: "assets"}, {ProjectId: req.ProjectId, Name: "logs"}}}, nil
}

func (f *fakeStorageServer) DeleteBucket(_ context.Context, req *storagev1.DeleteBucketRequest) (*storagev1.DeleteBucketResponse, error) {
	f.deleted = req
	return &storagev1.DeleteBucketResponse{Bucket: &storagev1.Bucket{ProjectId: req.ProjectId, Name: req.BucketName}}, nil
}

func (f *fakeStorageServer) RestoreBucket(_ context.Context, req *storagev1.RestoreBucketRequest) (*storagev1.Bucket, error) {
	f.restored = req
	return &storagev1.Bucket{ProjectId: req.ProjectId, Name: req.BucketName}, nil
}

func TestBucketsCreate_SendsRequestAndPrintsName(t *testing.T) {
	// Arrange
	fake := &fakeStorageServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "create", "--project", "p-1", "--name", "assets", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("execStorageCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.ProjectId != "p-1" || fake.created.Name != "assets" || fake.created.EnvironmentRef != "env-1" {
		t.Errorf("CreateBucket got %+v", fake.created)
	}
	if !strings.Contains(stdout.String(), "assets") {
		t.Errorf("output = %q, want the bucket name", stdout.String())
	}
}

func TestBucketsCreate_RequiresProjectAndName(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeStorageServer{})

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "create", "--name", "assets")

	// Assert
	if err == nil {
		t.Fatal("create without --project: want error, got nil")
	}
}

func TestBucketsGet_PrintsBucket(t *testing.T) {
	// Arrange
	fake := &fakeStorageServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "get", "assets", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("execStorageCommand: %v", err)
	}
	if fake.got == nil || fake.got.ProjectId != "p-1" || fake.got.BucketName != "assets" {
		t.Errorf("GetBucket got %+v", fake.got)
	}
	if !strings.Contains(stdout.String(), "phys-assets") {
		t.Errorf("output = %q, want the physical name", stdout.String())
	}
}

func TestBucketsGet_PropagatesError(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeStorageServer{getErr: status.Error(codes.NotFound, "no such bucket")})

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "get", "missing", "--project", "p-1")

	// Assert
	if err == nil {
		t.Fatal("get missing bucket: want error, got nil")
	}
}

func TestBucketsList_RendersEveryBucket(t *testing.T) {
	// Arrange
	fake := &fakeStorageServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "list", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("execStorageCommand: %v", err)
	}
	if fake.listed == nil || fake.listed.ProjectId != "p-1" {
		t.Errorf("ListBuckets got %+v", fake.listed)
	}
	for _, want := range []string{"assets", "logs"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output = %q, want %q listed", stdout.String(), want)
		}
	}
}

func TestBucketsDelete_WithYesSendsRequest(t *testing.T) {
	// Arrange
	fake := &fakeStorageServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "delete", "assets", "--project", "p-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("execStorageCommand: %v", err)
	}
	if fake.deleted == nil || fake.deleted.ProjectId != "p-1" || fake.deleted.BucketName != "assets" {
		t.Errorf("DeleteBucket got %+v", fake.deleted)
	}
	if !strings.Contains(stdout.String(), "restore") {
		t.Errorf("output = %q, want a hint that the deletion can be undone with restore", stdout.String())
	}
}

func TestBucketsRestore_SendsRequest(t *testing.T) {
	// Arrange
	fake := &fakeStorageServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "restore", "assets", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("execStorageCommand: %v", err)
	}
	if fake.restored == nil || fake.restored.ProjectId != "p-1" || fake.restored.BucketName != "assets" {
		t.Errorf("RestoreBucket got %+v", fake.restored)
	}
}

func TestBucketsCredentials_SendsRequestedAccessesAndPrintsEnvExports(t *testing.T) {
	// Arrange
	fake := &fakeStorageServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "credentials", "assets", "--project", "p-1", "--access", "read,write")

	// Assert
	if err != nil {
		t.Fatalf("execStorageCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.credsReq == nil || fake.credsReq.ProjectId != "p-1" || fake.credsReq.BucketName != "assets" ||
		len(fake.credsReq.Accesses) != 2 ||
		fake.credsReq.Accesses[0] != storagev1.DataAccess_DATA_ACCESS_READ ||
		fake.credsReq.Accesses[1] != storagev1.DataAccess_DATA_ACCESS_WRITE {
		t.Errorf("GetStorageCredentials got %+v", fake.credsReq)
	}
	for _, want := range []string{"export AWS_ACCESS_KEY_ID=AKID", "export AWS_SECRET_ACCESS_KEY=SECRET", "export AWS_SESSION_TOKEN=TOKEN", "phys-assets"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output = %q, want %q", stdout.String(), want)
		}
	}
}

func TestBucketsCredentials_DefaultsToReadOnly(t *testing.T) {
	// Arrange
	fake := &fakeStorageServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "credentials", "assets", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("execStorageCommand: %v", err)
	}
	if len(fake.credsReq.Accesses) != 1 || fake.credsReq.Accesses[0] != storagev1.DataAccess_DATA_ACCESS_READ {
		t.Errorf("accesses = %v, want [READ] (least privilege by default)", fake.credsReq.Accesses)
	}
}

func TestBucketsCredentials_RejectsUnknownAccessWithoutCallingServer(t *testing.T) {
	// Arrange
	fake := &fakeStorageServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "credentials", "assets", "--project", "p-1", "--access", "admin")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "admin") {
		t.Fatalf("err = %v, want an error naming the invalid access", err)
	}
	if fake.credsReq != nil {
		t.Errorf("server was called with %+v despite the invalid access", fake.credsReq)
	}
}

func TestBucketsCredentials_JSONOutputIncludesCredentials(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeStorageServer{})

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "credentials", "assets", "--project", "p-1", "-o", "json")

	// Assert
	if err != nil {
		t.Fatalf("execStorageCommand: %v", err)
	}
	if strings.Contains(stdout.String(), "export ") || !strings.Contains(stdout.String(), "SECRET") {
		t.Errorf("output = %q, want JSON containing the secret and no shell exports", stdout.String())
	}
}

func TestBucketsCredentials_ExportsTheS3EndpointWhenTheServerReturnsOne(t *testing.T) {
	// Arrange
	fake := &fakeStorageServer{s3Endpoint: "https://s3.example.com"}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "credentials", "assets", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("execStorageCommand: %v", err)
	}
	if !strings.Contains(stdout.String(), "export AWS_ENDPOINT_URL=https://s3.example.com") {
		t.Errorf("output = %q, want an AWS_ENDPOINT_URL export", stdout.String())
	}
}

func TestBucketsCredentials_OmitsTheEndpointExportWhenTheServerReturnsNone(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeStorageServer{})

	// Act
	err := execStorageCommand(t, f, stdout, "buckets", "credentials", "assets", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("execStorageCommand: %v", err)
	}
	if strings.Contains(stdout.String(), "AWS_ENDPOINT_URL") {
		t.Errorf("output = %q, want no AWS_ENDPOINT_URL when the server has no public endpoint", stdout.String())
	}
}

// The output is meant for `eval`. Values come from the server, so a secret or
// endpoint with shell metacharacters must come back as data, never run.
func TestBucketsCredentials_ShellOutputRoundTripsValuesWithMetacharacters(t *testing.T) {
	// Arrange
	hostile := "s3cr$(touch pwned)`id`';echo bad #\"x"
	fake := &fakeStorageServer{secret: hostile, s3Endpoint: "http://h.example:9000;echo bad"}
	f, stdout := newTestFactory(t, fake)
	if err := execStorageCommand(t, f, stdout, "buckets", "credentials", "assets", "--project", "p-1"); err != nil {
		t.Fatalf("execStorageCommand: %v", err)
	}
	dir := t.TempDir()

	// Act
	cmd := exec.Command("sh", "-c", stdout.String()+"\nprintf '%s\\n%s' \"$AWS_SECRET_ACCESS_KEY\" \"$AWS_ENDPOINT_URL\"")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("sh failed: %v\n%s", err, out)
	}
	if want := hostile + "\nhttp://h.example:9000;echo bad"; string(out) != want {
		t.Errorf("sh printed %q, want %q (values must round-trip as data)", out, want)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("evaluating the output created files %v: a value was executed", entries)
	}
}
