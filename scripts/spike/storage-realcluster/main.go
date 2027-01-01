// Command storage-realcluster checks the Storage Service against a real
// cluster: it creates a Bucket CRD through storage.Service (the code path
// storage-admin uses), waits for a running storage-controller to provision it
// in SeaweedFS, then exercises GetStorageCredentials with real STS - the
// issued credentials must read/write their own bucket and nothing else - and
// finally soft-deletes the bucket.
//
// Prerequisites (see deploy/helm/seaweedfs/README.md): the CRDs and seaweedfs-s3
// Secret are applied, a storage-controller is running against the same
// cluster, and the SeaweedFS S3 gateway is reachable at SPIKE_S3_ENDPOINT
// (e.g. kubectl -n paas-storage port-forward svc/seaweedfs-s3 8333).
//
//	SPIKE_S3_ENDPOINT=http://127.0.0.1:8333 SPIKE_S3_ACCESS_KEY=... \
//	SPIKE_S3_SECRET_KEY=... SPIKE_STS_ROLE_ARN=arn:aws:iam::role/TenantAccess \
//	go run ./scripts/spike/storage-realcluster
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/storage"
	"github.com/lon9/minerva/services/storage/seaweedfs"
)

const (
	provisionTimeout = 60 * time.Second
	pollInterval     = time.Second
	s3Region         = "us-east-1"
)

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatalf("FAIL: %v", err)
	}
	fmt.Println("OK: Bucket provisioned by storage-controller, STS credentials confined to their bucket, soft delete accepted")
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("%s is required", key)
	}
	return v
}

func run(ctx context.Context) error {
	endpoint := mustEnv("SPIKE_S3_ENDPOINT")
	accessKey, secretKey := mustEnv("SPIKE_S3_ACCESS_KEY"), mustEnv("SPIKE_S3_SECRET_KEY")

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return err
	}
	if err := paasv1beta1.AddToScheme(scheme); err != nil {
		return err
	}
	kube, err := client.New(ctrl.GetConfigOrDie(), client.Options{Scheme: scheme})
	if err != nil {
		return fmt.Errorf("kubernetes client: %w", err)
	}
	issuer, err := seaweedfs.NewSTSIssuer(seaweedfs.STSConfig{
		Endpoint: endpoint, AccessKey: accessKey, SecretKey: secretKey, RoleARN: mustEnv("SPIKE_STS_ROLE_ARN"),
	})
	if err != nil {
		return err
	}
	svc := storage.NewService(kube, storage.WithCells(staticCell{storage.CellClient{Issuer: issuer}}))

	projectID := "00000000-0000-4000-8000-" + fmt.Sprintf("%012x", time.Now().UnixNano()&0xffffffffffff)
	suffix := fmt.Sprintf("%x", time.Now().UnixNano()&0xffffff)
	names := []string{"spike-a-" + suffix, "spike-b-" + suffix}
	for _, n := range names {
		if _, err := svc.CreateBucket(ctx, projectID, n, "env-spike", nil, ""); err != nil {
			return fmt.Errorf("CreateBucket %s: %w", n, err)
		}
	}
	physical := map[string]string{}
	for _, n := range names {
		b, err := waitProvisioned(ctx, svc, projectID, n)
		if err != nil {
			return err
		}
		physical[n] = b.Status.PhysicalName
		fmt.Printf("provisioned %s -> %s (versioning=%v)\n", n, b.Status.PhysicalName, b.Status.VersioningEnabled)
		if !b.Status.VersioningEnabled {
			return fmt.Errorf("%s: versioning not enabled", n)
		}
	}

	creds, err := svc.GetStorageCredentials(ctx, projectID, names[0], []storage.DataAccess{storage.DataAccessRead, storage.DataAccessWrite})
	if err != nil {
		return fmt.Errorf("GetStorageCredentials: %w", err)
	}
	tenant := s3.New(s3.Options{
		BaseEndpoint: aws.String(endpoint), Region: s3Region, UsePathStyle: true,
		Credentials: credentials.NewStaticCredentialsProvider(creds.AccessKeyID, creds.SecretAccessKey, creds.SessionToken),
	})
	own, other := physical[names[0]], physical[names[1]]
	body := []byte("hello from the spike")
	if _, err := tenant.PutObject(ctx, &s3.PutObjectInput{Bucket: &own, Key: aws.String("k"), Body: bytes.NewReader(body)}); err != nil {
		return fmt.Errorf("write own bucket: %w", err)
	}
	got, err := tenant.GetObject(ctx, &s3.GetObjectInput{Bucket: &own, Key: aws.String("k")})
	if err != nil {
		return fmt.Errorf("read own bucket: %w", err)
	}
	data, _ := io.ReadAll(got.Body)
	got.Body.Close()
	if !bytes.Equal(data, body) {
		return fmt.Errorf("read back %q, want %q", data, body)
	}
	if _, err := tenant.PutObject(ctx, &s3.PutObjectInput{Bucket: &other, Key: aws.String("k"), Body: bytes.NewReader(body)}); err == nil {
		return errors.New("credentials for bucket A could write bucket B (tenant isolation broken)")
	}
	if _, err := tenant.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &own, Key: aws.String("k")}); err == nil {
		return errors.New("credentials without delete access could delete an object")
	}
	fmt.Println("STS credentials: own bucket read/write OK; other bucket and delete denied")

	for _, n := range names {
		if _, err := svc.DeleteBucket(ctx, projectID, n); err != nil {
			return fmt.Errorf("DeleteBucket %s: %w", n, err)
		}
	}
	if _, err := svc.GetStorageCredentials(ctx, projectID, names[0], []storage.DataAccess{storage.DataAccessRead}); !errors.Is(err, storage.ErrBucketNotFound) {
		return fmt.Errorf("credentials for a soft-deleted bucket: err=%v, want ErrBucketNotFound", err)
	}
	return nil
}

func waitProvisioned(ctx context.Context, svc *storage.Service, projectID, name string) (*paasv1beta1.Bucket, error) {
	deadline := time.Now().Add(provisionTimeout)
	for {
		b, err := svc.GetBucket(ctx, projectID, name)
		if err != nil {
			return nil, fmt.Errorf("GetBucket %s: %w", name, err)
		}
		if b.Status.PhysicalName != "" && meta.IsStatusConditionTrue(b.Status.Conditions, paasv1beta1.ConditionBucketReady) {
			return b, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%s not provisioned within %s (is storage-controller running?), status=%+v", name, provisionTimeout, b.Status)
		}
		time.Sleep(pollInterval)
	}
}

// staticCell resolves every cell name to one client (the spike has one SeaweedFS).
type staticCell struct{ c storage.CellClient }

func (s staticCell) Get(context.Context, string) (storage.CellClient, error) { return s.c, nil }
