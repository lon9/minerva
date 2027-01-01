package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/storage"
)

// fakeSystemBuckets records what the platform handler forwards.
type fakeSystemBuckets struct {
	ensureService, ensurePurpose string
	ensureVersioning             bool
	ensureCalls                  int
	credService, credPurpose     string
	credPrefix                   string
	credAccesses                 []storage.DataAccess
	credCalls                    int
	expireService, expirePurpose string
	expirePrefix                 string
	expireDays                   int32
	expireCalls                  int
	err                          error
}

func (f *fakeSystemBuckets) ExpirePrefix(_ context.Context, service, purpose, prefix string, days int32) error {
	f.expireCalls++
	f.expireService, f.expirePurpose, f.expirePrefix, f.expireDays = service, purpose, prefix, days
	return f.err
}

func (f *fakeSystemBuckets) Ensure(_ context.Context, service, purpose string, versioning bool) (string, error) {
	f.ensureCalls++
	f.ensureService, f.ensurePurpose, f.ensureVersioning = service, purpose, versioning
	if f.err != nil {
		return "", f.err
	}
	return "sys-" + service + "-" + purpose, nil
}

func (f *fakeSystemBuckets) Credentials(_ context.Context, service, purpose, prefix string, accesses []storage.DataAccess) (storage.Credentials, error) {
	f.credCalls++
	f.credService, f.credPurpose, f.credPrefix, f.credAccesses = service, purpose, prefix, accesses
	if f.err != nil {
		return storage.Credentials{}, f.err
	}
	return storage.Credentials{
		AccessKeyID: "AK", SecretAccessKey: "SK", SessionToken: "ST",
		Expiration: time.Unix(1_700_000_000, 0), PhysicalBucket: "sys-" + service + "-" + purpose,
	}, nil
}

// serviceRequest is a request from the service account named serviceName.
// trusted decides whether that name is backed by the trusted_system_service
// status; a tenant can name its own service account anything.
func serviceRequest[T any](msg *T, serviceName string, trusted bool) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "sa-1")
	if trusted {
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalServiceName, serviceName)
	}
	return req
}

func TestPlatformServer_EnsureSystemBucket_UsesTheAuthenticatedServiceName(t *testing.T) {
	// Arrange
	ops := &fakeSystemBuckets{}
	srv := storage.NewPlatformServer(ops)

	// Act
	resp, err := srv.EnsureSystemBucket(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.EnsureSystemBucketRequest{Purpose: "blobs", VersioningEnabled: true}, "container-registry", true)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "sys-container-registry-blobs", resp.GetBucketName())
	require.Equal(t, "container-registry", ops.ensureService)
	require.Equal(t, "blobs", ops.ensurePurpose)
	require.True(t, ops.ensureVersioning)
}

func TestPlatformServer_RejectsCallersThatAreNotTrustedSystemServices(t *testing.T) {
	// A tenant service account may carry any name; without the trusted
	// status the name proves nothing.
	for name, mk := range map[string]func() *storagev1.EnsureSystemBucketRequest{
		"untrusted service account": func() *storagev1.EnsureSystemBucketRequest {
			return serviceRequest(&storagev1.EnsureSystemBucketRequest{Purpose: "blobs"}, "container-registry", false)
		},
		"trusted without a service name": func() *storagev1.EnsureSystemBucketRequest {
			return serviceRequest(&storagev1.EnsureSystemBucketRequest{Purpose: "blobs"}, "", true)
		},
		"user": func() *storagev1.EnsureSystemBucketRequest {
			req := &storagev1.EnsureSystemBucketRequest{Purpose: "blobs"}
			connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
			connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "u-1")
			connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
			return req
		},
		"no principal": func() *storagev1.EnsureSystemBucketRequest {
			return &storagev1.EnsureSystemBucketRequest{Purpose: "blobs"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			ops := &fakeSystemBuckets{}
			srv := storage.NewPlatformServer(ops)

			_, err := srv.EnsureSystemBucket(connecttest.WithRequest(t, context.Background(), mk()))

			require.Error(t, err)
			require.Zero(t, ops.ensureCalls)
		})
	}
}

func TestPlatformServer_RejectsAnUntrustedCallerOfGetSystemBucketCredentials(t *testing.T) {
	ops := &fakeSystemBuckets{}
	srv := storage.NewPlatformServer(ops)

	_, err := srv.GetSystemBucketCredentials(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.GetSystemBucketCredentialsRequest{
		Purpose: "blobs", Accesses: []storagev1.DataAccess{storagev1.DataAccess_DATA_ACCESS_READ},
	}, "container-registry", false)))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.credCalls)
}

func TestPlatformServer_GetSystemBucketCredentials_IssuesForTheCallersOwnBucket(t *testing.T) {
	// Arrange
	ops := &fakeSystemBuckets{}
	srv := storage.NewPlatformServer(ops)

	// Act
	resp, err := srv.GetSystemBucketCredentials(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.GetSystemBucketCredentialsRequest{
		Purpose:  "archive",
		Accesses: []storagev1.DataAccess{storagev1.DataAccess_DATA_ACCESS_READ, storagev1.DataAccess_DATA_ACCESS_WRITE},
	}, "audit-writer", true)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "audit-writer", ops.credService)
	require.Equal(t, "archive", ops.credPurpose)
	require.Equal(t, []storage.DataAccess{storage.DataAccessRead, storage.DataAccessWrite}, ops.credAccesses)
	require.Equal(t, "AK", resp.GetAccessKeyId())
	require.Equal(t, "SK", resp.GetSecretAccessKey())
	require.Equal(t, "ST", resp.GetSessionToken())
	require.Equal(t, "sys-audit-writer-archive", resp.GetPhysicalBucket())
	require.Equal(t, int64(1_700_000_000), resp.GetExpireTime().GetSeconds())
}

func TestPlatformServer_GetSystemBucketCredentials_RejectsUnknownOrEmptyAccesses(t *testing.T) {
	for name, accesses := range map[string][]storagev1.DataAccess{
		"empty":       nil,
		"unspecified": {storagev1.DataAccess_DATA_ACCESS_UNSPECIFIED},
	} {
		t.Run(name, func(t *testing.T) {
			ops := &fakeSystemBuckets{}
			srv := storage.NewPlatformServer(ops)

			_, err := srv.GetSystemBucketCredentials(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.GetSystemBucketCredentialsRequest{Purpose: "blobs", Accesses: accesses}, "container-registry", true)))

			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Zero(t, ops.credCalls)
		})
	}
}

func TestPlatformServer_MapsServiceErrorsToConnectCodes(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		code connect.Code
	}{
		"invalid argument":        {storage.ErrInvalidArgument, connect.CodeInvalidArgument},
		"system buckets disabled": {storage.ErrSystemBucketsUnavailable, connect.CodeUnavailable},
		"credentials disabled":    {storage.ErrCredentialsUnavailable, connect.CodeUnavailable},
		"unexpected":              {errors.New("boom"), connect.CodeInternal},
	} {
		t.Run(name, func(t *testing.T) {
			srv := storage.NewPlatformServer(&fakeSystemBuckets{err: tc.err})

			_, err := srv.EnsureSystemBucket(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.EnsureSystemBucketRequest{Purpose: "blobs"}, "container-registry", true)))

			require.Equal(t, tc.code, connect.CodeOf(err))
		})
	}
}

func TestPlatformServer_ExpireSystemBucketPrefix_UsesTheAuthenticatedServiceName(t *testing.T) {
	// Arrange
	ops := &fakeSystemBuckets{}
	srv := storage.NewPlatformServer(ops)

	// Act
	_, err := srv.ExpireSystemBucketPrefix(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.ExpireSystemBucketPrefixRequest{Purpose: "backups", Prefix: "db-1/", ExpireAfterDays: 7}, "database", true)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "database", ops.expireService)
	require.Equal(t, "backups", ops.expirePurpose)
	require.Equal(t, "db-1/", ops.expirePrefix)
	require.Equal(t, int32(7), ops.expireDays)
}

func TestPlatformServer_ExpireSystemBucketPrefix_RejectsAnUntrustedCaller(t *testing.T) {
	// Arrange
	ops := &fakeSystemBuckets{}
	srv := storage.NewPlatformServer(ops)

	// Act
	_, err := srv.ExpireSystemBucketPrefix(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.ExpireSystemBucketPrefixRequest{Purpose: "backups", Prefix: "db-1/", ExpireAfterDays: 7}, "database", false)))

	// Assert
	require.Error(t, err)
	require.Zero(t, ops.expireCalls)
}

// groupRequest is a trusted service account that may or may not carry a
// service name, but always carries the service group.
func groupRequest[T any](msg *T, serviceName, serviceGroup string) *T {
	req := serviceRequest(msg, serviceName, true)
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalServiceGroup, serviceGroup)
	if serviceName == "" {
		connecttest.Header(req).Del(forwardauth.HeaderPrincipalServiceName)
	}
	return req
}

func TestPlatformServer_NamespacesBucketsByServiceGroupBeforeServiceName(t *testing.T) {
	// A per-cluster service account (database-backup-credentials-wl2) has no
	// service_name but shares the service_group, so every cluster lands on the
	// same bucket (ADR-0092).
	for name, req := range map[string]*storagev1.EnsureSystemBucketRequest{
		"group only":         groupRequest(&storagev1.EnsureSystemBucketRequest{Purpose: "backups"}, "", "database"),
		"group beats a name": groupRequest(&storagev1.EnsureSystemBucketRequest{Purpose: "backups"}, "database-backup-credentials", "database"),
	} {
		t.Run(name, func(t *testing.T) {
			ops := &fakeSystemBuckets{}
			srv := storage.NewPlatformServer(ops)

			_, err := srv.EnsureSystemBucket(connecttest.WithRequest(t, context.Background(), req))

			require.NoError(t, err)
			require.Equal(t, "database", ops.ensureService)
		})
	}
}

func TestPlatformServer_GetSystemBucketCredentials_PassesThePrefixToTheService(t *testing.T) {
	ops := &fakeSystemBuckets{}
	srv := storage.NewPlatformServer(ops)

	_, err := srv.GetSystemBucketCredentials(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.GetSystemBucketCredentialsRequest{
		Purpose: "backups", Prefix: "proj-a",
		Accesses: []storagev1.DataAccess{storagev1.DataAccess_DATA_ACCESS_READ},
	}, "database", true)))

	require.NoError(t, err)
	require.Equal(t, "proj-a", ops.credPrefix)
}
