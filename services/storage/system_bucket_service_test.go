package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/storage"
)

// fakeSystemBackend records the bucket operations a SystemBucketService makes.
type fakeSystemBackend struct {
	ensured   []string
	versioned []string
	ensureErr error
	expired   []expiry
	expireErr error
}

type expiry struct {
	bucket, prefix string
	days           int32
}

func (f *fakeSystemBackend) ExpirePrefix(_ context.Context, bucket, prefix string, days int32) error {
	f.expired = append(f.expired, expiry{bucket, prefix, days})
	return f.expireErr
}

func (f *fakeSystemBackend) EnsureBucket(_ context.Context, name string) error {
	f.ensured = append(f.ensured, name)
	return f.ensureErr
}

func (f *fakeSystemBackend) EnableVersioning(_ context.Context, name string) error {
	f.versioned = append(f.versioned, name)
	return nil
}

func TestSystemBucketService_Ensure_CreatesTheCallersNamespacedBucket(t *testing.T) {
	// Arrange
	backend := &fakeSystemBackend{}
	svc := storage.NewSystemBucketService(backend, nil)

	// Act
	name, err := svc.Ensure(context.Background(), "container-registry", "blobs", false)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "sys-container-registry-blobs", name)
	require.Equal(t, []string{"sys-container-registry-blobs"}, backend.ensured)
	require.Empty(t, backend.versioned)
}

func TestSystemBucketService_Ensure_EnablesVersioningOnlyWhenAsked(t *testing.T) {
	backend := &fakeSystemBackend{}
	svc := storage.NewSystemBucketService(backend, nil)

	_, err := svc.Ensure(context.Background(), "audit-writer", "archive", true)

	require.NoError(t, err)
	require.Equal(t, []string{"sys-audit-writer-archive"}, backend.versioned)
}

func TestSystemBucketService_Ensure_IsIdempotent(t *testing.T) {
	backend := &fakeSystemBackend{}
	svc := storage.NewSystemBucketService(backend, nil)

	first, err1 := svc.Ensure(context.Background(), "build", "logs", false)
	second, err2 := svc.Ensure(context.Background(), "build", "logs", false)

	require.NoError(t, err1)
	require.NoError(t, err2)
	require.Equal(t, first, second)
}

func TestSystemBucketService_Ensure_RejectsAMalformedPurposeBeforeTouchingTheBackend(t *testing.T) {
	backend := &fakeSystemBackend{}
	svc := storage.NewSystemBucketService(backend, nil)

	_, err := svc.Ensure(context.Background(), "build", "logs-x", false)

	require.ErrorIs(t, err, storage.ErrInvalidArgument)
	require.Empty(t, backend.ensured)
}

func TestSystemBucketService_Ensure_ABackendFailureIsNotAnInvalidArgument(t *testing.T) {
	backend := &fakeSystemBackend{ensureErr: errors.New("s3 down")}
	svc := storage.NewSystemBucketService(backend, nil)

	_, err := svc.Ensure(context.Background(), "build", "logs", false)

	require.Error(t, err)
	require.NotErrorIs(t, err, storage.ErrInvalidArgument)
}

func TestSystemBucketService_Ensure_WithoutABackendIsUnavailable(t *testing.T) {
	svc := storage.NewSystemBucketService(nil, nil)

	_, err := svc.Ensure(context.Background(), "build", "logs", false)

	require.ErrorIs(t, err, storage.ErrSystemBucketsUnavailable)
}

func TestSystemBucketService_Credentials_AreConfinedToTheCallersOwnBucket(t *testing.T) {
	// Arrange
	issuer := &fakeIssuer{creds: storage.Credentials{AccessKeyID: "AK", SecretAccessKey: "SK", SessionToken: "ST"}}
	svc := storage.NewSystemBucketService(&fakeSystemBackend{}, issuer)

	// Act
	got, err := svc.Credentials(context.Background(), "audit-writer", "archive", "", []storage.DataAccess{storage.DataAccessRead})

	// Assert
	require.NoError(t, err)
	require.Equal(t, "AK", got.AccessKeyID)
	require.Equal(t, "sys-audit-writer-archive", got.PhysicalBucket)
	require.Contains(t, issuer.policy, "arn:aws:s3:::sys-audit-writer-archive/*")
	require.NotContains(t, issuer.policy, "s3:PutObject")
	require.NotContains(t, issuer.policy, "bkt-")
	require.Equal(t, storage.CredentialLifetime, issuer.duration)
}

func TestSystemBucketService_Credentials_NeverReachAnotherServicesBucket(t *testing.T) {
	// Arrange: "build" asks for purpose "logs"; the bucket of service
	// "build-logs" (purpose "x") must stay out of reach.
	issuer := &fakeIssuer{}
	svc := storage.NewSystemBucketService(&fakeSystemBackend{}, issuer)

	// Act
	_, err := svc.Credentials(context.Background(), "build", "logs", "", []storage.DataAccess{storage.DataAccessWrite})

	// Assert
	require.NoError(t, err)
	require.NotContains(t, issuer.policy, "sys-build-logs-x")
	require.Contains(t, issuer.policy, "arn:aws:s3:::sys-build-logs/*")
}

func TestSystemBucketService_Credentials_RejectsInvalidInputBeforeIssuing(t *testing.T) {
	for name, tc := range map[string]struct {
		purpose  string
		accesses []storage.DataAccess
	}{
		"hyphenated purpose": {"logs-x", []storage.DataAccess{storage.DataAccessRead}},
		"no accesses":        {"logs", nil},
		"unknown access":     {"logs", []storage.DataAccess{"admin"}},
	} {
		t.Run(name, func(t *testing.T) {
			issuer := &fakeIssuer{}
			svc := storage.NewSystemBucketService(&fakeSystemBackend{}, issuer)

			_, err := svc.Credentials(context.Background(), "build", tc.purpose, "", tc.accesses)

			require.ErrorIs(t, err, storage.ErrInvalidArgument)
			require.Zero(t, issuer.calls)
		})
	}
}

func TestSystemBucketService_Credentials_WithoutAnIssuerIsUnavailable(t *testing.T) {
	svc := storage.NewSystemBucketService(&fakeSystemBackend{}, nil)

	_, err := svc.Credentials(context.Background(), "build", "logs", "", []storage.DataAccess{storage.DataAccessRead})

	require.ErrorIs(t, err, storage.ErrCredentialsUnavailable)
}

func TestSystemBucketService_Credentials_AnIssuerFailureIsUnavailable(t *testing.T) {
	svc := storage.NewSystemBucketService(&fakeSystemBackend{}, &fakeIssuer{err: errors.New("sts down")})

	_, err := svc.Credentials(context.Background(), "build", "logs", "", []storage.DataAccess{storage.DataAccessRead})

	require.ErrorIs(t, err, storage.ErrCredentialsUnavailable)
}

func TestSystemBucketService_ExpirePrefix_TargetsTheCallersOwnBucket(t *testing.T) {
	// Arrange
	backend := &fakeSystemBackend{}
	svc := storage.NewSystemBucketService(backend, nil)

	// Act
	err := svc.ExpirePrefix(context.Background(), "database", "backups", "db-1/", 7)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []expiry{{"sys-database-backups", "db-1/", 7}}, backend.expired)
}

func TestSystemBucketService_ExpirePrefix_RejectsInputThatCouldExpireMoreThanIntended(t *testing.T) {
	for name, tc := range map[string]struct {
		purpose, prefix string
		days            int32
	}{
		"empty prefix would expire the whole bucket": {"backups", "", 7},
		"prefix without a trailing slash":            {"backups", "db-1", 7},
		"zero days":                                  {"backups", "db-1/", 0},
		"negative days":                              {"backups", "db-1/", -1},
		"malformed purpose":                          {"back-ups", "db-1/", 7},
	} {
		t.Run(name, func(t *testing.T) {
			backend := &fakeSystemBackend{}
			svc := storage.NewSystemBucketService(backend, nil)

			err := svc.ExpirePrefix(context.Background(), "database", tc.purpose, tc.prefix, tc.days)

			require.ErrorIs(t, err, storage.ErrInvalidArgument)
			require.Empty(t, backend.expired)
		})
	}
}

func TestSystemBucketService_ExpirePrefix_WithoutABackendIsUnavailable(t *testing.T) {
	svc := storage.NewSystemBucketService(nil, nil)

	err := svc.ExpirePrefix(context.Background(), "database", "backups", "db-1/", 7)

	require.ErrorIs(t, err, storage.ErrSystemBucketsUnavailable)
}

func TestSystemBucketService_Credentials_WithAPrefixAreConfinedToIt(t *testing.T) {
	issuer := &fakeIssuer{creds: storage.Credentials{AccessKeyID: "AK", SecretAccessKey: "SK", SessionToken: "ST"}}
	svc := storage.NewSystemBucketService(&fakeSystemBackend{}, issuer)

	_, err := svc.Credentials(context.Background(), "database", "backups", "proj-a",
		[]storage.DataAccess{storage.DataAccessRead, storage.DataAccessDelete})

	require.NoError(t, err)
	require.Contains(t, issuer.policy, "arn:aws:s3:::sys-database-backups/proj-a/*")
	require.NotContains(t, issuer.policy, "sys-database-backups/*")
	require.Contains(t, issuer.policy, "proj-a/*\"") // the s3:prefix condition
}

func TestSystemBucketService_Credentials_RejectAPrefixThatCouldWiden(t *testing.T) {
	svc := storage.NewSystemBucketService(&fakeSystemBackend{}, &fakeIssuer{})

	_, err := svc.Credentials(context.Background(), "database", "backups", "../other", []storage.DataAccess{storage.DataAccessRead})

	require.ErrorIs(t, err, storage.ErrInvalidArgument)
}

func TestDefaultCellSystemBucketService_usesTheDefaultCellOnly(t *testing.T) {
	// Arrange
	other, def := &fakeSystemBackend{}, &fakeSystemBackend{}
	svc := storage.NewDefaultCellSystemBucketService(cellMap{
		"other":   {System: other},
		"default": {System: def},
	})

	// Act
	_, err := svc.Ensure(context.Background(), "build", "logs", true)

	// Assert
	require.NoError(t, err)
	require.NotEmpty(t, def.ensured)
	require.Empty(t, other.ensured)
}

// The build service presigns source uploads for the address clients reach (ADR-0164).
func TestDefaultCellSystemBucketService_credentialsCarryThePublicEndpoint(t *testing.T) {
	svc := storage.NewDefaultCellSystemBucketService(cellMap{
		"default": {System: &fakeSystemBackend{}, Issuer: issuerFunc(func() (storage.Credentials, error) {
			return storage.Credentials{AccessKeyID: "k"}, nil
		}), PublicS3Endpoint: "https://s3.example.com"},
	})

	creds, err := svc.Credentials(context.Background(), "build", "sources", "sources/p1", []storage.DataAccess{storage.DataAccessRead})

	require.NoError(t, err)
	require.Equal(t, "https://s3.example.com", creds.S3Endpoint)
}

type issuerFunc func() (storage.Credentials, error)

func (f issuerFunc) AssumeRole(context.Context, string, time.Duration) (storage.Credentials, error) {
	return f()
}

func TestDefaultCellSystemBucketService_isUnavailableWithoutADefaultCell(t *testing.T) {
	svc := storage.NewDefaultCellSystemBucketService(cellMap{})

	_, err := svc.Ensure(context.Background(), "build", "logs", true)

	require.ErrorIs(t, err, storage.ErrSystemBucketsUnavailable)
}
