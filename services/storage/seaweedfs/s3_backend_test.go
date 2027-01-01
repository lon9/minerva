package seaweedfs_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/lon9/minerva/services/storage"
	"github.com/lon9/minerva/services/storage/seaweedfs"
)

const (
	testAccessKey = "minerva-test"
	testSecretKey = "minerva-test-secret"
)

// newSeaweedFS starts a single-process SeaweedFS (master+volume+filer+S3) and
// returns its S3 endpoint. Without an identities file the S3 gateway accepts
// any credentials.
func newSeaweedFS(t *testing.T) string {
	t.Helper()
	ctx := context.Background()

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		Image:        "chrislusf/seaweedfs:4.59",
		Cmd:          []string{"server", "-s3", "-dir=/data", "-volume.max=10"},
		ExposedPorts: []string{"8333/tcp"},
		WaitingFor:   wait.ForListeningPort("8333/tcp").WithStartupTimeout(2 * time.Minute),
		Started:      true,
	})
	if err != nil {
		t.Fatalf("start seaweedfs container: %v", err)
	}
	t.Cleanup(func() {
		if err := container.Terminate(context.Background()); err != nil {
			t.Logf("terminate seaweedfs container: %v", err)
		}
	})

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "8333/tcp")
	if err != nil {
		t.Fatalf("mapped port: %v", err)
	}
	return fmt.Sprintf("http://%s:%s", host, port.Port())
}

func newRawClient(endpoint string) *s3.Client {
	return s3.New(s3.Options{
		BaseEndpoint: aws.String(endpoint),
		Region:       "us-east-1",
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider(testAccessKey, testSecretKey, ""),
	})
}

func newBackend(t *testing.T) (*seaweedfs.S3Backend, *s3.Client) {
	t.Helper()
	endpoint := newSeaweedFS(t)
	backend, err := seaweedfs.NewS3Backend(seaweedfs.Config{
		Endpoint:  endpoint,
		AccessKey: testAccessKey,
		SecretKey: testSecretKey,
	})
	if err != nil {
		t.Fatalf("NewS3Backend: %v", err)
	}
	return backend, newRawClient(endpoint)
}

func TestNewS3Backend_RejectsIncompleteConfig(t *testing.T) {
	tests := map[string]seaweedfs.Config{
		"missing endpoint":   {AccessKey: "a", SecretKey: "s"},
		"missing access key": {Endpoint: "http://localhost:8333", SecretKey: "s"},
		"missing secret key": {Endpoint: "http://localhost:8333", AccessKey: "a"},
	}
	for name, cfg := range tests {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := seaweedfs.NewS3Backend(cfg)

			// Assert
			if err == nil {
				t.Fatal("NewS3Backend() error = nil, want error")
			}
		})
	}
}

func TestS3Backend_EnsureBucketIsIdempotent(t *testing.T) {
	// Arrange
	backend, raw := newBackend(t)
	ctx := context.Background()

	// Act
	err1 := backend.EnsureBucket(ctx, "bkt-ensure")
	err2 := backend.EnsureBucket(ctx, "bkt-ensure")

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("EnsureBucket twice: %v, %v; want nil, nil", err1, err2)
	}
	if _, err := raw.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String("bkt-ensure")}); err != nil {
		t.Fatalf("HeadBucket after EnsureBucket: %v", err)
	}
}

func TestS3Backend_EnableVersioningTurnsVersioningOn(t *testing.T) {
	// Arrange
	backend, raw := newBackend(t)
	ctx := context.Background()
	if err := backend.EnsureBucket(ctx, "bkt-ver"); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}

	// Act
	err1 := backend.EnableVersioning(ctx, "bkt-ver")
	err2 := backend.EnableVersioning(ctx, "bkt-ver")

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("EnableVersioning twice: %v, %v; want nil, nil", err1, err2)
	}
	out, err := raw.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: aws.String("bkt-ver")})
	if err != nil {
		t.Fatalf("GetBucketVersioning: %v", err)
	}
	if out.Status != s3types.BucketVersioningStatusEnabled {
		t.Fatalf("versioning status = %q, want Enabled", out.Status)
	}
}

func TestS3Backend_DeleteBucketPurgesAllObjectVersions(t *testing.T) {
	// Arrange: a versioned bucket holding several versions of one key plus a
	// delete marker, which a plain DeleteBucket would refuse to remove.
	backend, raw := newBackend(t)
	ctx := context.Background()
	if err := backend.EnsureBucket(ctx, "bkt-purge"); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}
	if err := backend.EnableVersioning(ctx, "bkt-purge"); err != nil {
		t.Fatalf("EnableVersioning: %v", err)
	}
	for _, body := range []string{"v1", "v2", "v3"} {
		if _, err := raw.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{
			Bucket: aws.String("bkt-purge"), Key: aws.String("dir/key"), Body: bytes.NewReader([]byte(body)),
		})); err != nil {
			t.Fatalf("PutObject: %v", err)
		}
	}
	if _, err := raw.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String("bkt-purge"), Key: aws.String("dir/key")}); err != nil {
		t.Fatalf("DeleteObject (delete marker): %v", err)
	}

	// Act
	err := backend.DeleteBucket(ctx, "bkt-purge")

	// Assert
	if err != nil {
		t.Fatalf("DeleteBucket: %v", err)
	}
	if _, err := raw.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String("bkt-purge")}); err == nil {
		t.Fatal("HeadBucket after DeleteBucket: error = nil, want not found")
	}
}

func TestS3Backend_BucketUsageCountsEveryVersionButNotDeleteMarkers(t *testing.T) {
	// Arrange: three versions of one key (2+3+4 bytes), a second key (5 bytes)
	// and a delete marker, which holds no data.
	backend, raw := newBackend(t)
	ctx := context.Background()
	if err := backend.EnsureBucket(ctx, "bkt-usage"); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}
	if err := backend.EnableVersioning(ctx, "bkt-usage"); err != nil {
		t.Fatalf("EnableVersioning: %v", err)
	}
	puts := []struct{ key, body string }{{"a", "v1"}, {"a", "v22"}, {"a", "v333"}, {"b", "12345"}}
	for _, p := range puts {
		if _, err := raw.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{
			Bucket: aws.String("bkt-usage"), Key: aws.String(p.key), Body: bytes.NewReader([]byte(p.body)),
		})); err != nil {
			t.Fatalf("PutObject: %v", err)
		}
	}
	if _, err := raw.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String("bkt-usage"), Key: aws.String("b")}); err != nil {
		t.Fatalf("DeleteObject (delete marker): %v", err)
	}

	// Act
	got, err := backend.BucketUsage(ctx, "bkt-usage")

	// Assert
	if err != nil {
		t.Fatalf("BucketUsage: %v", err)
	}
	if got.Objects != 4 || got.Bytes != 14 {
		t.Fatalf("BucketUsage = %+v, want 4 objects and 14 bytes", got)
	}
}

func TestS3Backend_BucketUsageOfMissingBucketReturnsErrPhysicalBucketNotFound(t *testing.T) {
	// Arrange
	backend, _ := newBackend(t)

	// Act
	_, err := backend.BucketUsage(context.Background(), "bkt-missing")

	// Assert
	if !errors.Is(err, storage.ErrPhysicalBucketNotFound) {
		t.Fatalf("BucketUsage error = %v, want storage.ErrPhysicalBucketNotFound", err)
	}
}

func TestS3Backend_BucketUsageOfEmptyBucketIsZero(t *testing.T) {
	// Arrange
	backend, _ := newBackend(t)
	ctx := context.Background()
	if err := backend.EnsureBucket(ctx, "bkt-empty"); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}

	// Act
	got, err := backend.BucketUsage(ctx, "bkt-empty")

	// Assert
	if err != nil {
		t.Fatalf("BucketUsage: %v", err)
	}
	if got.Objects != 0 || got.Bytes != 0 {
		t.Fatalf("BucketUsage = %+v, want zero", got)
	}
}

func TestS3Backend_DeleteBucketOnMissingBucketSucceeds(t *testing.T) {
	// Arrange
	backend, _ := newBackend(t)

	// Act
	err := backend.DeleteBucket(context.Background(), "bkt-never-existed")

	// Assert
	if err != nil {
		t.Fatalf("DeleteBucket on missing bucket: %v, want nil (idempotent)", err)
	}
}

// usageScanObjectsEnv sizes the large-bucket scan below; the default keeps the
// test quick while still spanning several ListObjectVersions pages (1000 keys each).
const usageScanObjectsEnv = "MINERVA_USAGE_SCAN_OBJECTS"

func TestS3Backend_BucketUsageScansAPaginatedBucketAndReportsTheTime(t *testing.T) {
	// Arrange: more versions than one list page holds, written concurrently.
	objects := 3000
	if v := os.Getenv(usageScanObjectsEnv); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			t.Fatalf("%s=%q is not a positive integer", usageScanObjectsEnv, v)
		}
		objects = n
	}
	backend, raw := newBackend(t)
	ctx := context.Background()
	if err := backend.EnsureBucket(ctx, "bkt-scan"); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}
	if err := backend.EnableVersioning(ctx, "bkt-scan"); err != nil {
		t.Fatalf("EnableVersioning: %v", err)
	}
	const writers = 16
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for w := range writers {
		wg.Go(func() {
			for i := w; i < objects; i += writers {
				_, err := raw.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{
					Bucket: aws.String("bkt-scan"), Key: aws.String(fmt.Sprintf("obj/%06d", i)), Body: bytes.NewReader([]byte("xxxx")),
				}))
				if err != nil {
					errs <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("PutObject: %v", err)
	}

	// Act
	start := time.Now()
	got, err := backend.BucketUsage(ctx, "bkt-scan")
	elapsed := time.Since(start)

	// Assert: every page was followed, and the scan time is on record for sizing the refresh interval.
	if err != nil {
		t.Fatalf("BucketUsage: %v", err)
	}
	if got.Objects != int64(objects) || got.Bytes != int64(objects)*4 {
		t.Fatalf("BucketUsage = %+v, want %d objects and %d bytes", got, objects, objects*4)
	}
	t.Logf("BucketUsage scanned %d objects in %s (%.0f objects/s)", objects, elapsed, float64(objects)/elapsed.Seconds())
}

func TestS3Backend_ExpirePrefixAccumulatesRulesAndIsIdempotent(t *testing.T) {
	// Arrange
	backend, raw := newBackend(t)
	ctx := context.Background()
	if err := backend.EnsureBucket(ctx, "bkt-exp"); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}

	// Act: the first call meets a bucket with no lifecycle configuration at all
	errs := []error{
		backend.ExpirePrefix(ctx, "bkt-exp", "db-1/", 7),
		backend.ExpirePrefix(ctx, "bkt-exp", "db-2/", 7),
		backend.ExpirePrefix(ctx, "bkt-exp", "db-1/", 7),
	}

	// Assert
	for _, err := range errs {
		if err != nil {
			t.Fatalf("ExpirePrefix: %v", err)
		}
	}
	out, err := raw.GetBucketLifecycleConfiguration(ctx, &s3.GetBucketLifecycleConfigurationInput{Bucket: aws.String("bkt-exp")})
	if err != nil {
		t.Fatalf("GetBucketLifecycleConfiguration: %v", err)
	}
	got := map[string]int32{}
	for _, r := range out.Rules {
		got[aws.ToString(r.Filter.Prefix)] = aws.ToInt32(r.Expiration.Days)
	}
	if len(out.Rules) != 2 || got["db-1/"] != 7 || got["db-2/"] != 7 {
		t.Fatalf("rules = %v (%d), want db-1/ and db-2/ once each at 7 days", got, len(out.Rules))
	}
}

// A bucket that was never created has nothing to expire: a Database service that
// is enabled for a Project but never created a Database holds no backups, and the
// Project deletion cascade must not stall on it.
func TestS3Backend_ExpirePrefixOnMissingBucketIsANoOp(t *testing.T) {
	// Arrange
	backend, _ := newBackend(t)

	// Act
	err := backend.ExpirePrefix(context.Background(), "bkt-never-created", "db-1/", 7)

	// Assert
	if err != nil {
		t.Fatalf("ExpirePrefix on a missing bucket = %v, want nil", err)
	}
}

func TestS3Backend_PingTellsAReachableCellFromAnUnreachableOne(t *testing.T) {
	backend, _ := newBackend(t)
	ctx := context.Background()
	if err := backend.Ping(ctx); err != nil {
		t.Fatalf("Ping() = %v, want nil", err)
	}

	dead, err := seaweedfs.NewS3Backend(seaweedfs.Config{Endpoint: "http://127.0.0.1:1", AccessKey: "a", SecretKey: "s"})
	if err != nil {
		t.Fatalf("NewS3Backend: %v", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := dead.Ping(ctx); err == nil {
		t.Fatal("Ping() of a dead endpoint = nil, want an error")
	}
}
