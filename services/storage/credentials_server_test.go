package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authztest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/storage"
)

// keyedChecker allows only the listed permission keys and records every key it
// was asked about.
type keyedChecker struct {
	allowed map[string]bool
	asked   []string
}

func (k *keyedChecker) CheckPermission(_ context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	k.asked = append(k.asked, in.GetPermissionKey())
	return &iamv1.CheckPermissionResponse{Allowed: k.allowed[in.GetPermissionKey()]}, nil
}

func allowKeys(keys ...string) *keyedChecker {
	k := &keyedChecker{allowed: map[string]bool{}}
	for _, key := range keys {
		k.allowed[key] = true
	}
	return k
}

func allDataKeys() *keyedChecker {
	return allowKeys("storage.data.read", "storage.data.write", "storage.data.delete")
}

type fakeBroker struct {
	calls      int
	gotProject string
	gotBucket  string
	gotAccess  []storage.DataAccess
	creds      storage.Credentials
	err        error
}

func (f *fakeBroker) GetStorageCredentials(_ context.Context, projectID, bucket string, accesses []storage.DataAccess) (storage.Credentials, error) {
	f.calls++
	f.gotProject, f.gotBucket, f.gotAccess = projectID, bucket, accesses
	return f.creds, f.err
}

func credentialRequest(accesses ...storagev1.DataAccess) *storagev1.GetStorageCredentialsRequest {
	return withCaller(&storagev1.GetStorageCredentialsRequest{
		ProjectId: testProject, BucketName: "assets", Accesses: accesses,
	})
}

func newCredentialServer(authz *keyedChecker, broker *fakeBroker, opts ...storage.ServerOption) *storage.Server {
	opts = append(opts, storage.WithCredentialBroker(broker))
	return storage.NewServer(&fakeBucketOps{}, authz, opts...)
}

func TestServer_GetStorageCredentials_issuesWhenEveryRequestedAccessIsPermitted(t *testing.T) {
	// Arrange
	exp := time.Unix(9000, 0)
	broker := &fakeBroker{creds: storage.Credentials{AccessKeyID: "AK", SecretAccessKey: "SK", SessionToken: "ST", Expiration: exp, PhysicalBucket: testPhysicalName}}
	authz := allowKeys("storage.data.read", "storage.data.write")
	s := newCredentialServer(authz, broker)

	// Act
	resp, err := s.GetStorageCredentials(connecttest.WithRequest(t, context.Background(), credentialRequest(storagev1.DataAccess_DATA_ACCESS_READ, storagev1.DataAccess_DATA_ACCESS_WRITE)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"storage.data.read", "storage.data.write"}, authz.asked)
	require.Equal(t, []storage.DataAccess{storage.DataAccessRead, storage.DataAccessWrite}, broker.gotAccess)
	require.Equal(t, "AK", resp.GetAccessKeyId())
	require.Equal(t, "SK", resp.GetSecretAccessKey())
	require.Equal(t, "ST", resp.GetSessionToken())
	require.Equal(t, int64(9000), resp.GetExpireTime().GetSeconds())
	require.Equal(t, testPhysicalName, resp.GetPhysicalBucket())
}

func TestServer_GetStorageCredentials_deniesWholeRequestWhenOneAccessIsNotPermitted(t *testing.T) {
	// Holding read must not let the caller smuggle write or delete in.
	cases := map[string][]storagev1.DataAccess{
		"write on top of read":   {storagev1.DataAccess_DATA_ACCESS_READ, storagev1.DataAccess_DATA_ACCESS_WRITE},
		"delete without it":      {storagev1.DataAccess_DATA_ACCESS_DELETE},
		"unpermitted at the end": {storagev1.DataAccess_DATA_ACCESS_READ, storagev1.DataAccess_DATA_ACCESS_DELETE},
	}
	for name, accesses := range cases {
		t.Run(name, func(t *testing.T) {
			broker := &fakeBroker{}
			s := newCredentialServer(allowKeys("storage.data.read"), broker)

			_, err := s.GetStorageCredentials(connecttest.WithRequest(t, context.Background(), credentialRequest(accesses...)))

			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, broker.calls, "no credentials may be issued when any access is denied")
		})
	}
}

func TestServer_GetStorageCredentials_rejectsUnspecifiedOrEmptyAccessesWithoutIssuing(t *testing.T) {
	cases := map[string][]storagev1.DataAccess{
		"empty":       nil,
		"unspecified": {storagev1.DataAccess_DATA_ACCESS_UNSPECIFIED},
		"unknown":     {storagev1.DataAccess(99)},
	}
	for name, accesses := range cases {
		t.Run(name, func(t *testing.T) {
			broker := &fakeBroker{}
			s := newCredentialServer(allDataKeys(), broker)

			_, err := s.GetStorageCredentials(connecttest.WithRequest(t, context.Background(), credentialRequest(accesses...)))

			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Zero(t, broker.calls)
		})
	}
}

func TestServer_GetStorageCredentials_failsClosedWhenPermissionCheckDenies(t *testing.T) {
	broker := &fakeBroker{}
	s := storage.NewServer(&fakeBucketOps{}, authztest.NewDenyAllPermissionChecker(), storage.WithCredentialBroker(broker))

	_, err := s.GetStorageCredentials(connecttest.WithRequest(t, context.Background(), credentialRequest(storagev1.DataAccess_DATA_ACCESS_READ)))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, broker.calls)
}

func TestServer_GetStorageCredentials_mapsServiceErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"not found", storage.ErrBucketNotFound, connect.CodeNotFound},
		{"not provisioned", storage.ErrBucketNotReady, connect.CodeFailedPrecondition},
		{"sts unavailable", storage.ErrCredentialsUnavailable, connect.CodeUnavailable},
		{"invalid", storage.ErrInvalidArgument, connect.CodeInvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newCredentialServer(allDataKeys(), &fakeBroker{err: tc.err})

			_, err := s.GetStorageCredentials(connecttest.WithRequest(t, context.Background(), credentialRequest(storagev1.DataAccess_DATA_ACCESS_READ)))

			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServer_GetStorageCredentials_isUnavailableWithoutABroker(t *testing.T) {
	s := storage.NewServer(&fakeBucketOps{}, allDataKeys())

	_, err := s.GetStorageCredentials(connecttest.WithRequest(t, context.Background(), credentialRequest(storagev1.DataAccess_DATA_ACCESS_READ)))

	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}

func TestServer_GetStorageCredentials_auditsIssuanceWithoutSecrets(t *testing.T) {
	rec := &captureRecorder{}
	broker := &fakeBroker{creds: storage.Credentials{AccessKeyID: "AK", SecretAccessKey: "TOP-SECRET", SessionToken: "TOKEN"}}
	s := newCredentialServer(allDataKeys(), broker, storage.WithAuditRecorder(rec))

	_, err := s.GetStorageCredentials(connecttest.WithRequest(t, context.Background(), credentialRequest(storagev1.DataAccess_DATA_ACCESS_READ, storagev1.DataAccess_DATA_ACCESS_DELETE)))

	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "storage.credentials.issue", e.Action)
	require.Equal(t, "assets", e.ResourceID)
	require.Equal(t, testProject, e.ProjectID)
	require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
	require.Contains(t, e.Metadata, `"read"`)
	require.Contains(t, e.Metadata, `"delete"`)
	require.NotContains(t, e.Metadata, "TOP-SECRET")
	require.NotContains(t, e.Metadata, "TOKEN")
}

func TestServer_GetStorageCredentials_returnsThePublicS3EndpointWhenConfigured(t *testing.T) {
	// Arrange
	broker := &fakeBroker{creds: storage.Credentials{AccessKeyID: "AK", PhysicalBucket: testPhysicalName, S3Endpoint: "https://s3.example.com"}}
	s := newCredentialServer(allDataKeys(), broker)

	// Act
	resp, err := s.GetStorageCredentials(connecttest.WithRequest(t, context.Background(), credentialRequest(storagev1.DataAccess_DATA_ACCESS_READ)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "https://s3.example.com", resp.GetS3Endpoint())
}

func TestServer_GetStorageCredentials_leavesTheS3EndpointEmptyWhenNotConfigured(t *testing.T) {
	// Arrange
	broker := &fakeBroker{creds: storage.Credentials{AccessKeyID: "AK", PhysicalBucket: testPhysicalName}}
	s := newCredentialServer(allDataKeys(), broker)

	// Act
	resp, err := s.GetStorageCredentials(connecttest.WithRequest(t, context.Background(), credentialRequest(storagev1.DataAccess_DATA_ACCESS_READ)))

	// Assert
	require.NoError(t, err)
	require.Empty(t, resp.GetS3Endpoint())
}
