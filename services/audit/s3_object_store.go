package audit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/s3util"
	"github.com/lon9/minerva/pkg/svcoperator"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

const (
	// archiveS3Region is a placeholder: the S3-compatible store ignores it but
	// the SigV4 signer needs one.
	archiveS3Region = "us-east-1"

	// credentialRefreshMargin is how close to expiry cached credentials are
	// replaced, so an upload never starts with credentials about to lapse.
	credentialRefreshMargin = time.Minute
)

// storageDataWriterRole is the write-only predefined role (storage.data.write
// only; no delete or overwrite, ADR-0051) Audit Log Service grants its service
// group to write archive objects (ADR-0098).
const storageDataWriterRole = "storage.data.writer"

// StorageCredentialsGetter is the subset of storagev1.StorageServiceClient the
// store needs.
type StorageCredentialsGetter interface {
	GetStorageCredentials(ctx context.Context, in *storagev1.GetStorageCredentialsRequest, opts ...grpc.CallOption) (*storagev1.GetStorageCredentialsResponse, error)
}

// S3ObjectStore is the ArchiveObjectStore backed by Storage Service. It writes
// with short-lived, write-only credentials Storage issues to Audit Log Service
// itself, so it can neither read nor delete nor overwrite what it archived
// (ADR-0044 方針2, ADR-0051).
type S3ObjectStore struct {
	granter  svcoperator.ServiceGroupRoleGranter
	creds    StorageCredentialsGetter
	endpoint string

	mu      sync.Mutex
	granted map[string]bool
	cached  map[credentialKey]cachedClient
}

type credentialKey struct{ project, bucket string }

type cachedClient struct {
	client     *s3.Client
	physical   string
	validUntil time.Time
}

var _ ArchiveObjectStore = (*S3ObjectStore)(nil)

// NewS3ObjectStore returns a store that grants itself the writer role through
// granter and gets write credentials from creds. endpoint is the S3 endpoint
// to use when Storage does not return one.
func NewS3ObjectStore(granter svcoperator.ServiceGroupRoleGranter, creds StorageCredentialsGetter, endpoint string) *S3ObjectStore {
	return &S3ObjectStore{
		granter:  granter,
		creds:    creds,
		endpoint: endpoint,
		granted:  map[string]bool{},
		cached:   map[credentialKey]cachedClient{},
	}
}

// Put writes data to key in the project's bucket. The writer role is granted
// once per project per process (AlreadyExists is success); credentials are
// reused until shortly before they expire.
func (s *S3ObjectStore) Put(ctx context.Context, projectID, bucket, key string, data []byte) error {
	if err := s.ensureGranted(ctx, projectID); err != nil {
		return err
	}
	client, physical, err := s.clientFor(ctx, projectID, bucket)
	if err != nil {
		return err
	}
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(physical), Key: aws.String(key), Body: bytes.NewReader(data),
	}); err != nil {
		return fmt.Errorf("audit: put %s into bucket %s of project %s: %w", key, bucket, projectID, err)
	}
	return nil
}

func (s *S3ObjectStore) ensureGranted(ctx context.Context, projectID string) error {
	s.mu.Lock()
	done := s.granted[projectID]
	s.mu.Unlock()
	if done {
		return nil
	}
	if _, err := s.granter.GrantRoleToServiceGroup(ctx, &iamv1.GrantRoleToServiceGroupRequest{ProjectId: projectID, RoleName: storageDataWriterRole}); err != nil && status.Code(err) != codes.AlreadyExists {
		return fmt.Errorf("audit: grant storage data writer role for project %s: %w", projectID, err)
	}
	s.mu.Lock()
	s.granted[projectID] = true
	s.mu.Unlock()
	return nil
}

func (s *S3ObjectStore) clientFor(ctx context.Context, projectID, bucket string) (*s3.Client, string, error) {
	k := credentialKey{projectID, bucket}
	s.mu.Lock()
	c, ok := s.cached[k]
	s.mu.Unlock()
	if ok && time.Now().Add(credentialRefreshMargin).Before(c.validUntil) {
		return c.client, c.physical, nil
	}

	resp, err := s.creds.GetStorageCredentials(ctx, &storagev1.GetStorageCredentialsRequest{
		ProjectId: projectID, BucketName: bucket,
		Accesses: []storagev1.DataAccess{storagev1.DataAccess_DATA_ACCESS_WRITE},
	})
	if err != nil {
		return nil, "", fmt.Errorf("audit: get write credentials for bucket %s of project %s: %w", bucket, projectID, err)
	}
	endpoint := resp.GetS3Endpoint()
	if endpoint == "" {
		endpoint = s.endpoint
	}
	if endpoint == "" {
		return nil, "", errors.New("audit: no S3 endpoint: Storage returned none and none is configured")
	}
	client := s3util.NewClient(endpoint, archiveS3Region, resp.GetAccessKeyId(), resp.GetSecretAccessKey(), resp.GetSessionToken())
	s.mu.Lock()
	s.cached[k] = cachedClient{client: client, physical: resp.GetPhysicalBucket(), validUntil: resp.GetExpireTime().AsTime()}
	s.mu.Unlock()
	return client, resp.GetPhysicalBucket(), nil
}
