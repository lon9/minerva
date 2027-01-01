package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"google.golang.org/grpc"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// s3RefreshMargin is how long before expiry the source fetches a new set. The
// AWS SDK v1 container provider refetches within 5 minutes of expiry, so a set
// served inside that window would make it refetch on every request; refreshing
// at twice that keeps every served set outside it (ADR-0093 Risks).
const s3RefreshMargin = 10 * time.Minute

// s3FetchTimeout bounds one Storage call. Get holds a lock across it so that
// concurrent callers share the fetch, so a stalled Storage must not pin them.
const s3FetchTimeout = 10 * time.Second

// errS3CredentialsUnavailable means no unexpired credentials are held and
// Storage could not issue new ones.
var errS3CredentialsUnavailable = errors.New("registry: no valid S3 credentials")

// s3CredentialsClient is the subset of storagev1.StoragePlatformAdminServiceClient
// S3CredentialSource needs. It deliberately has no EnsureSystemBucket
// (ADR-0093 Decision 6).
type s3CredentialsClient interface {
	GetSystemBucketCredentials(ctx context.Context, in *storagev1.GetSystemBucketCredentialsRequest, opts ...grpc.CallOption) (*storagev1.GetStorageCredentialsResponse, error)
}

// S3Credentials is one set of temporary credentials for zot's blob bucket.
type S3Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	Token           string
	Expiration      time.Time
}

// S3CredentialSource holds zot's STS credentials and renews them shortly before
// they expire, so requests never each hit Storage (ADR-0093 Decision 2).
type S3CredentialSource struct {
	client s3CredentialsClient
	now    func() time.Time

	mu   sync.Mutex
	held S3Credentials
}

// S3CredentialSourceOption customises an S3CredentialSource.
type S3CredentialSourceOption func(*S3CredentialSource)

// WithS3CredentialClock replaces time.Now, for tests.
func WithS3CredentialClock(now func() time.Time) S3CredentialSourceOption {
	return func(s *S3CredentialSource) { s.now = now }
}

func NewS3CredentialSource(client s3CredentialsClient, opts ...S3CredentialSourceOption) *S3CredentialSource {
	s := &S3CredentialSource{client: client, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Get returns credentials valid beyond the refresh margin, fetching a new set
// when needed. If the fetch fails it falls back to the held set while that is
// still unexpired (ADR-0093 Decision 5); otherwise it fails. Concurrent callers
// share one fetch.
func (s *S3CredentialSource) Get(ctx context.Context) (S3Credentials, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.held.Expiration.Sub(s.now()) > s3RefreshMargin {
		return s.held, nil
	}
	fresh, err := s.fetch(ctx)
	if err == nil {
		s.held = fresh
		return fresh, nil
	}
	if s.held.Expiration.After(s.now()) {
		return s.held, nil
	}
	return S3Credentials{}, fmt.Errorf("%w: %w", errS3CredentialsUnavailable, err)
}

func (s *S3CredentialSource) fetch(ctx context.Context) (S3Credentials, error) {
	ctx, cancel := context.WithTimeout(ctx, s3FetchTimeout)
	defer cancel()
	resp, err := s.client.GetSystemBucketCredentials(ctx, &storagev1.GetSystemBucketCredentialsRequest{
		Purpose: BlobsBucketPurpose,
		// delete is for zot's GC, which removes unreferenced blobs.
		Accesses: []storagev1.DataAccess{
			storagev1.DataAccess_DATA_ACCESS_READ,
			storagev1.DataAccess_DATA_ACCESS_WRITE,
			storagev1.DataAccess_DATA_ACCESS_DELETE,
		},
	})
	if err != nil {
		return S3Credentials{}, fmt.Errorf("registry: get %q system bucket credentials: %w", BlobsBucketPurpose, err)
	}
	if resp.GetAccessKeyId() == "" || resp.GetSecretAccessKey() == "" || resp.GetSessionToken() == "" || resp.GetExpireTime() == nil {
		return S3Credentials{}, errors.New("registry: Storage returned incomplete credentials")
	}
	creds := S3Credentials{
		AccessKeyID:     resp.GetAccessKeyId(),
		SecretAccessKey: resp.GetSecretAccessKey(),
		Token:           resp.GetSessionToken(),
		Expiration:      resp.GetExpireTime().AsTime(),
	}
	if !creds.Expiration.After(s.now()) {
		return S3Credentials{}, fmt.Errorf("registry: Storage returned credentials already expired at %s", creds.Expiration.Format(time.RFC3339))
	}
	return creds, nil
}

// s3CredentialsJSON is the container credential provider's wire format, which
// the SDK parses with exactly these field names.
type s3CredentialsJSON struct {
	AccessKeyID     string `json:"AccessKeyId"`
	SecretAccessKey string `json:"SecretAccessKey"`
	Token           string `json:"Token"`
	Expiration      string `json:"Expiration"`
}

// NewS3CredentialsHandler serves the credentials in the ECS container
// credential format. There is no authorization: the listener is loopback-only
// inside zot's Pod (ADR-0093 Decision 4).
func NewS3CredentialsHandler(source *S3CredentialSource, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		creds, err := source.Get(r.Context())
		if err != nil {
			// 503 makes the SDK retry; the cause stays in the log, not the body.
			logger.WarnContext(r.Context(), "registry-s3-credentials: no credentials to serve", "error", err)
			http.Error(w, "credentials unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if err := json.NewEncoder(w).Encode(s3CredentialsJSON{
			AccessKeyID:     creds.AccessKeyID,
			SecretAccessKey: creds.SecretAccessKey,
			Token:           creds.Token,
			Expiration:      creds.Expiration.UTC().Format(time.RFC3339),
		}); err != nil {
			logger.WarnContext(r.Context(), "registry-s3-credentials: write response", "error", err)
		}
	})
}
