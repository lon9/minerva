package build

import (
	"context"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/s3util"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// Source uploads (ADR-0164): a tenant puts a .tar.gz into the build service's system bucket
// through a presigned URL, and the Build Pod fetches it through another.
const (
	// SourcesBucketPurpose names the bucket sys-<service>-sources.
	SourcesBucketPurpose = "sources"

	sourcesPrefix     = "sources/"
	sourcesExpireDays = 1

	// MaxSourceBytes caps the compressed upload, MaxSourceUnpackedBytes what it unpacks to.
	MaxSourceBytes         = 64 << 20
	MaxSourceUnpackedBytes = 512 << 20

	uploadURLTTL = 15 * time.Minute
	// downloadURLTTL covers a Pod waiting for a node or an image; the storage credentials
	// behind the URL live an hour.
	downloadURLTTL = time.Hour
)

var (
	// sourceRefPattern is "<upload id>.<sha256>". The hash travels with the reference so the Build
	// Pod can refuse other content, and neither part can hold a path separator.
	sourceRefPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.([0-9a-f]{64})$`)
	sha256Pattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	projectPattern   = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
)

// sourceSHA returns the SHA-256 a source reference promises.
func sourceSHA(ref string) (string, error) {
	m := sourceRefPattern.FindStringSubmatch(ref)
	if m == nil {
		return "", invalidArgument("source.tarball_object_ref must be a value CreateSourceUpload returned")
	}
	return m[1], nil
}

// sourceKey places ref under projectID, so a reference only ever reads its own Project's uploads.
func sourceKey(projectID, ref string) (string, error) {
	if !projectPattern.MatchString(projectID) {
		return "", invalidArgument("project_id is not valid")
	}
	if _, err := sourceSHA(ref); err != nil {
		return "", err
	}
	return sourcesPrefix + projectID + "/" + ref + ".tar.gz", nil
}

// sourceStorageClient is the part of storagev1.StoragePlatformAdminServiceClient SourceStore needs.
type sourceStorageClient interface {
	systemBucketClient
	ExpireSystemBucketPrefix(ctx context.Context, in *storagev1.ExpireSystemBucketPrefixRequest, opts ...grpc.CallOption) (*storagev1.ExpireSystemBucketPrefixResponse, error)
}

// PresignedURL is one request anyone holding URL may make until Expires.
type PresignedURL struct {
	URL     string
	Expires time.Time
}

// SourceStore presigns requests for uploaded sources.
type SourceStore struct {
	storage sourceStorageClient

	mu      sync.Mutex
	ensured bool
}

// NewSourceStore wires a SourceStore over the Storage Service's system bucket API.
func NewSourceStore(storage sourceStorageClient) *SourceStore {
	return &SourceStore{storage: storage}
}

// UploadURL presigns the PUT of ref, accepting exactly sizeBytes.
func (s *SourceStore) UploadURL(ctx context.Context, projectID, ref string, sizeBytes int64) (PresignedURL, error) {
	key, err := sourceKey(projectID, ref)
	if err != nil {
		return PresignedURL{}, err
	}
	if err := s.ensureBucket(ctx); err != nil {
		return PresignedURL{}, err
	}
	presign, bucket, err := s.presigner(ctx, projectID, storagev1.DataAccess_DATA_ACCESS_WRITE)
	if err != nil {
		return PresignedURL{}, err
	}
	expires := time.Now().Add(uploadURLTTL)
	req, err := presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(bucket), Key: aws.String(key), ContentLength: aws.Int64(sizeBytes),
	}, s3.WithPresignExpires(uploadURLTTL))
	if err != nil {
		return PresignedURL{}, fmt.Errorf("presign source upload: %w", err)
	}
	return PresignedURL{URL: req.URL, Expires: expires}, nil
}

// DownloadURL presigns the GET of ref.
func (s *SourceStore) DownloadURL(ctx context.Context, projectID, ref string) (PresignedURL, error) {
	key, err := sourceKey(projectID, ref)
	if err != nil {
		return PresignedURL{}, err
	}
	presign, bucket, err := s.presigner(ctx, projectID, storagev1.DataAccess_DATA_ACCESS_READ)
	if err != nil {
		return PresignedURL{}, err
	}
	expires := time.Now().Add(downloadURLTTL)
	req, err := presign.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)},
		s3.WithPresignExpires(downloadURLTTL))
	if err != nil {
		return PresignedURL{}, fmt.Errorf("presign source download: %w", err)
	}
	return PresignedURL{URL: req.URL, Expires: expires}, nil
}

// presigner signs for the public S3 endpoint of the cell holding the bucket, with credentials
// limited to the Project's uploads.
func (s *SourceStore) presigner(ctx context.Context, projectID string, access storagev1.DataAccess) (*s3.PresignClient, string, error) {
	creds, err := s.storage.GetSystemBucketCredentials(ctx, &storagev1.GetSystemBucketCredentialsRequest{
		Purpose: SourcesBucketPurpose, Accesses: []storagev1.DataAccess{access}, Prefix: sourcesPrefix + projectID,
	})
	if err != nil {
		return nil, "", fmt.Errorf("get %q bucket credentials: %w", SourcesBucketPurpose, err)
	}
	if creds.GetS3Endpoint() == "" {
		return nil, "", fmt.Errorf("the storage cell has no public S3 endpoint")
	}
	client := s3util.NewClient(creds.GetS3Endpoint(), s3Region, creds.GetAccessKeyId(), creds.GetSecretAccessKey(), creds.GetSessionToken())
	return s3.NewPresignClient(client), creds.GetPhysicalBucket(), nil
}

// ensureBucket creates the bucket and its expiry rule once per process.
func (s *SourceStore) ensureBucket(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ensured {
		return nil
	}
	if _, err := s.storage.EnsureSystemBucket(ctx, &storagev1.EnsureSystemBucketRequest{Purpose: SourcesBucketPurpose}); err != nil {
		return fmt.Errorf("ensure %q system bucket: %w", SourcesBucketPurpose, err)
	}
	if _, err := s.storage.ExpireSystemBucketPrefix(ctx, &storagev1.ExpireSystemBucketPrefixRequest{
		Purpose: SourcesBucketPurpose, Prefix: sourcesPrefix, ExpireAfterDays: sourcesExpireDays,
	}); err != nil {
		return fmt.Errorf("expire %q uploads: %w", SourcesBucketPurpose, err)
	}
	s.ensured = true
	return nil
}
