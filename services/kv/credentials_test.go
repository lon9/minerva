package kv_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kvsecret"
	"github.com/lon9/minerva/services/kv"
)

var credStore = kvsecret.Store{ID: kvID(1), Name: "cache", Namespace: testNS}

// createdStore creates a KVStore through the service, so its Secrets exist as they do in production.
func createdStore(t *testing.T, opts ...kv.Option) (*kv.Service, client.Client) {
	t.Helper()
	c := newClient(t, readyEnvironment(testProject))
	s := newService(t, c, opts...)
	_, err := s.CreateKVStore(context.Background(), createInput("cache", paasv1beta1.KVPlanNano))
	require.NoError(t, err)
	return s, c
}

func TestGetConnectionInfo_returnsTheEndpointAndCAWithoutThePassword(t *testing.T) {
	// Arrange
	s, c := createdStore(t)
	password := string(getSecret(t, c, kvsecret.ConnSecretName(kvID(1))).Data[kvsecret.KeyPassword])

	// Act
	info, err := s.GetConnectionInfo(context.Background(), testProject, testEnvID, kvID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "cache."+testNS+".svc", info.Host)
	require.EqualValues(t, 6379, info.Port)
	require.Equal(t, "app", info.User)
	require.Equal(t, "rediss://app@cache."+testNS+".svc:6379", info.URI)
	require.Equal(t, string(getSecret(t, c, kvsecret.ConnSecretName(kvID(1))).Data[kvsecret.KeyCA]), info.CACert)
	require.NotContains(t, info.URI, password)
	require.NotContains(t, info.CACert+info.Host+info.User, password)
}

func TestReadKVCredentials_returnsThePasswordAndAURIThatEmbedsIt(t *testing.T) {
	// Arrange
	s, c := createdStore(t)
	password := string(getSecret(t, c, kvsecret.ConnSecretName(kvID(1))).Data[kvsecret.KeyPassword])

	// Act
	creds, err := s.ReadKVCredentials(context.Background(), testProject, testEnvID, kvID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "app", creds.User)
	require.Equal(t, password, creds.Password)
	require.Equal(t, credStore.URI(password), creds.URI)
}

func TestCredentialReads_hideAnotherProjectsEnvironmentAndUnknownIDs(t *testing.T) {
	// Arrange
	s, _ := createdStore(t)

	// Act
	_, infoErr := s.GetConnectionInfo(context.Background(), "other-project", testEnvID, kvID(1))
	_, credsErr := s.ReadKVCredentials(context.Background(), testProject, testEnvID, kvID(9))

	// Assert
	require.ErrorIs(t, infoErr, kv.ErrKVStoreNotFound)
	require.ErrorIs(t, credsErr, kv.ErrKVStoreNotFound)
}

func TestCredentialReads_areUnavailableWhileTheSecretIsMissing(t *testing.T) {
	// Arrange: a KVStore whose Secrets have not been written.
	c := newClient(t, readyEnvironment(testProject), existingKV(1, "cache"))
	s := newService(t, c)

	// Act
	_, infoErr := s.GetConnectionInfo(context.Background(), testProject, testEnvID, kvID(1))
	_, credsErr := s.ReadKVCredentials(context.Background(), testProject, testEnvID, kvID(1))
	rotateErr := s.RotateKVCredentials(context.Background(), testProject, testEnvID, kvID(1))

	// Assert
	require.ErrorIs(t, infoErr, kv.ErrCredentialsUnavailable)
	require.ErrorIs(t, credsErr, kv.ErrCredentialsUnavailable)
	require.ErrorIs(t, rotateErr, kv.ErrCredentialsUnavailable)
	require.Zero(t, getKV(t, c, kvID(1)).Spec.CredentialsGeneration, "a refused rotation restarts nothing")
}

func TestRotateKVCredentials_replacesThePasswordInBothSecretsAndBumpsTheGeneration(t *testing.T) {
	// Arrange
	q := &fakeQuota{}
	s, c := createdStore(t, kv.WithQuota(q))
	beforeConn := getSecret(t, c, kvsecret.ConnSecretName(kvID(1))).Data
	oldPassword := string(beforeConn[kvsecret.KeyPassword])
	q.deltas = nil

	// Act
	err := s.RotateKVCredentials(context.Background(), testProject, testEnvID, kvID(1))

	// Assert
	require.NoError(t, err)
	conn := getSecret(t, c, kvsecret.ConnSecretName(kvID(1))).Data
	server := getSecret(t, c, kvsecret.ServerSecretName(kvID(1))).Data
	require.NotEqual(t, oldPassword, string(conn[kvsecret.KeyPassword]))
	require.True(t, kvsecret.Current(credStore, conn, server), "both Secrets carry the new password")
	require.Equal(t, beforeConn[kvsecret.KeyCA], conn[kvsecret.KeyCA], "the CA is kept, so clients keep trusting the server")
	require.EqualValues(t, 1, getKV(t, c, kvID(1)).Spec.CredentialsGeneration, "the Pod restarts to read the new ACL file")
	require.Empty(t, q.deltas, "rotation changes no quota")

	// Act again
	require.NoError(t, s.RotateKVCredentials(context.Background(), testProject, testEnvID, kvID(1)))
	require.EqualValues(t, 2, getKV(t, c, kvID(1)).Spec.CredentialsGeneration)
}

func TestRotateKVCredentials_worksOnAStoppedStoreAndRefusesOneBeingDeleted(t *testing.T) {
	// Arrange
	s, c := createdStore(t)
	_, err := s.StopKVStore(context.Background(), testProject, testEnvID, kvID(1))
	require.NoError(t, err)

	// Act
	stoppedErr := s.RotateKVCredentials(context.Background(), testProject, testEnvID, kvID(1))
	stored := getKV(t, c, kvID(1))
	stored.Finalizers = []string{paasv1beta1.KVStoreFinalizer}
	require.NoError(t, c.Update(context.Background(), stored))
	require.NoError(t, c.Delete(context.Background(), stored), "the finalizer keeps it, with a deletionTimestamp")
	deletingErr := s.RotateKVCredentials(context.Background(), testProject, testEnvID, kvID(1))

	// Assert
	require.NoError(t, stoppedErr)
	require.ErrorIs(t, deletingErr, kv.ErrKVStoreDeleting)
}

func configRevisionReferencing(name string, kvIDs ...string) *paasv1beta1.ConfigRevision {
	rev := &paasv1beta1.ConfigRevision{}
	rev.Name, rev.Namespace = name, testNS
	for i, id := range kvIDs {
		rev.Spec.KVRefs = append(rev.Spec.KVRefs, paasv1beta1.KVRef{Name: fmt.Sprintf("V%d", i), KVID: id, Key: paasv1beta1.KVKeyURI})
	}
	return rev
}

func TestReferencingConfigRevisions_listsOnlyTheRevisionsThatPointAtTheKVStoreInNameOrder(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject),
		configRevisionReferencing("web-2", kvID(1)),
		configRevisionReferencing("api-1", kvID(2), kvID(1)),
		configRevisionReferencing("other-1", kvID(2)),
		configRevisionReferencing("plain-1"))
	s := newService(t, c)

	// Act
	got, err := s.ReferencingConfigRevisions(context.Background(), testProject, testEnvID, kvID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"api-1", "web-2"}, got)
}

func TestReferencingConfigRevisions_doesNotNeedTheKVStoreToExistButHidesOtherProjects(t *testing.T) {
	// Arrange: kvID(1) was just deleted.
	c := newClient(t, readyEnvironment(testProject), configRevisionReferencing("web-2", kvID(1)))
	s := newService(t, c)

	// Act
	got, err := s.ReferencingConfigRevisions(context.Background(), testProject, testEnvID, kvID(1))
	_, otherErr := s.ReferencingConfigRevisions(context.Background(), "other-project", testEnvID, kvID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"web-2"}, got)
	require.ErrorIs(t, otherErr, kv.ErrKVStoreNotFound)
}
