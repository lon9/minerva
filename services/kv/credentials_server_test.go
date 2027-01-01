package kv_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authztest"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	"github.com/lon9/minerva/services/kv"
)

type captureRecorder struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (c *captureRecorder) Record(_ context.Context, e auditlog.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

const secretPassword = "s3cr3t-p4ssw0rd"

func TestServer_GetConnectionInfoCarriesNoPassword(t *testing.T) {
	// Arrange
	ops := &fakeOps{info: kv.ConnectionInfo{Host: "cache.env-x.svc", Port: 6379, User: "app", CACert: "PEM", URI: "rediss://app@cache.env-x.svc:6379"}}
	s := kv.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetConnectionInfo(connecttest.WithRequest(t, context.Background(), withCaller(&kvv1.GetConnectionInfoRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "cache.env-x.svc", resp.Host)
	require.EqualValues(t, 6379, resp.Port)
	require.Equal(t, "app", resp.User)
	require.Equal(t, "PEM", resp.CaCert)
	require.Equal(t, "rediss://app@cache.env-x.svc:6379", resp.Uri)
}

func TestServer_EachCredentialsCallIsAuditedWithoutTheSecret(t *testing.T) {
	// Arrange
	ops := &fakeOps{creds: kv.Credentials{User: "app", Password: secretPassword, URI: "rediss://app:" + secretPassword + "@h:6379"}}
	rec := &captureRecorder{}
	s := kv.NewServer(ops, authztest.NewAllowAllPermissionChecker(), kv.WithAuditRecorder(rec))
	ctx := context.Background()

	// Act
	read, readErr := s.ReadKVCredentials(connecttest.WithRequest(t, ctx, withCaller(&kvv1.ReadKVCredentialsRequest{ProjectId: testProject, EnvironmentId: testEnvID, KvStoreId: kvID(1)})))
	_, readAgainErr := s.ReadKVCredentials(connecttest.WithRequest(t, ctx, withCaller(&kvv1.ReadKVCredentialsRequest{ProjectId: testProject, EnvironmentId: testEnvID, KvStoreId: kvID(1)})))
	_, rotateErr := s.RotateKVCredentials(connecttest.WithRequest(t, ctx, withCaller(&kvv1.RotateKVCredentialsRequest{ProjectId: testProject, EnvironmentId: testEnvID, KvStoreId: kvID(1)})))

	// Assert
	require.NoError(t, readErr)
	require.NoError(t, readAgainErr)
	require.NoError(t, rotateErr)
	require.Equal(t, secretPassword, read.Password)
	require.Len(t, rec.events, 3, "every read is its own event")
	require.Equal(t, "kv.credentials.read", rec.events[0].Action)
	require.Equal(t, "kv.credentials.read", rec.events[1].Action)
	require.Equal(t, "kv.credentials.rotate", rec.events[2].Action)
	for _, e := range rec.events {
		require.Equal(t, testProject, e.ProjectID)
		require.Equal(t, kvID(1), e.ResourceID)
		require.NotContains(t, e.Metadata, secretPassword)
		var meta map[string]any
		require.NoError(t, json.Unmarshal([]byte(e.Metadata), &meta))
		require.Equal(t, testEnvID, meta["environment_id"])
	}
}

func TestServer_AFailedCredentialsCallIsNotAuditedAsSuccess(t *testing.T) {
	// Arrange
	rec := &captureRecorder{}
	s := kv.NewServer(&fakeOps{err: kv.ErrCredentialsUnavailable}, authztest.NewAllowAllPermissionChecker(), kv.WithAuditRecorder(rec))

	// Act
	_, readErr := s.ReadKVCredentials(connecttest.WithRequest(t, context.Background(), withCaller(&kvv1.ReadKVCredentialsRequest{ProjectId: testProject})))
	_, rotateErr := s.RotateKVCredentials(connecttest.WithRequest(t, context.Background(), withCaller(&kvv1.RotateKVCredentialsRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(readErr))
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(rotateErr))
	require.Empty(t, rec.events)
}

func TestServer_RotateAndDeleteNameTheConfigRevisionsThatReferenceTheStore(t *testing.T) {
	// Arrange
	ops := &fakeOps{kv: existingKV(1, "cache"), referers: []string{"api-1", "web-2"}}
	s := kv.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	ctx := context.Background()

	// Act
	rotated, rotateErr := s.RotateKVCredentials(connecttest.WithRequest(t, ctx, withCaller(&kvv1.RotateKVCredentialsRequest{ProjectId: testProject})))
	deleted, deleteErr := s.DeleteKVStore(connecttest.WithRequest(t, ctx, withCaller(&kvv1.DeleteKVStoreRequest{ProjectId: testProject})))

	// Assert: a warning, never a refusal.
	require.NoError(t, rotateErr)
	require.NoError(t, deleteErr)
	require.Equal(t, []string{"api-1", "web-2"}, rotated.GetReferencingConfigRevisions())
	require.Equal(t, []string{"api-1", "web-2"}, deleted.GetReferencingConfigRevisions())
}

func TestServer_ACompletedOperationSurvivesTheReferencesLookupFailing(t *testing.T) {
	// Arrange
	ops := &fakeOps{kv: existingKV(1, "cache"), refErr: errors.New("kube unavailable")}
	s := kv.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	rotated, err := s.RotateKVCredentials(connecttest.WithRequest(t, context.Background(), withCaller(&kvv1.RotateKVCredentialsRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	require.Empty(t, rotated.GetReferencingConfigRevisions())
}
