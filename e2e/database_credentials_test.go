package e2e

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/services/config"
	"github.com/lon9/minerva/services/database"

	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

// cnpgCreatesCredentials plays CloudNativePG: it creates the <id>-app and <id>-ca Secrets.
func (h *databaseHarness) cnpgCreatesCredentials(t *testing.T, id string) {
	t.Helper()
	ctx := context.Background()
	app := &corev1.Secret{
		Name: id + "-app", Namespace: h.namespace,
		Type: corev1.SecretTypeBasicAuth,
		StringData: map[string]string{
			"username": "app", "password": "initial-password", "host": id + "-rw", "port": "5432", "dbname": "app",
			"uri": "postgresql://app:initial-password@" + id + "-rw." + h.namespace + ":5432/app",
		},
	}
	ca := &corev1.Secret{
		Name: id + "-ca", Namespace: h.namespace,
		StringData: map[string]string{"ca.crt": "PEM"},
	}
	require.NoError(t, h.kube.Create(ctx, app))
	require.NoError(t, h.kube.Create(ctx, ca))
}

func TestDatabaseCredentials_connectionInfoReadRotateAndConfigReferences(t *testing.T) {
	// Arrange
	h := newDatabaseHarness(t, database.DefaultLimits)
	ctx := context.Background()
	created, err := h.create(t, "orders-db")
	require.NoError(t, err)
	id := created.GetDatabaseId()
	scope := func() (string, string, string) { return h.projectID, h.environmentID, id }
	getInfo := func() (*databasev1.ConnectionInfo, error) {
		p, e, d := scope()
		resp, err := h.server.GetConnectionInfo(connecttest.WithRequest(t, ctx, asUser(&databasev1.GetConnectionInfoRequest{ProjectId: p, EnvironmentId: e, DatabaseId: d})))
		if err != nil {
			return nil, err
		}
		return resp, nil
	}

	// Act / Assert: nothing is available while the Database is provisioning.
	h.reconcileDatabase(t, id)
	_, err = getInfo()
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	// Act: CloudNativePG becomes healthy and creates the Secrets.
	h.operatorReports(t, id, healthyCluster(1))
	h.reconcileDatabase(t, id)
	h.cnpgCreatesCredentials(t, id)
	info, err := getInfo()

	// Assert: the connection info carries no password.
	require.NoError(t, err)
	require.Equal(t, id+"-rw."+h.namespace+".svc", info.GetHost())
	require.Equal(t, "PEM", info.GetCaCert())
	require.NotContains(t, info.GetUri(), "initial-password")

	// Act: the Config service validates a database_ref against the real CRD schema and CEL.
	cfgSvc := config.NewService(h.kube, staticEnvironments{info: envensure.Info{ID: h.environmentID, ProjectID: h.projectID, Name: "Prod"}}, config.NewK8sSecretStore(h.kube))
	rev, err := cfgSvc.CreateConfigRevision(ctx, config.CreateInput{
		ProjectID: h.projectID, EnvironmentID: h.environmentID, ConfigName: "app",
		DatabaseRefs: []paasv1beta1.DatabaseRef{{Name: "DATABASE_URL", DatabaseID: id, Key: paasv1beta1.DatabaseKeyURI}},
	})
	require.NoError(t, err)
	_, err = cfgSvc.CreateConfigRevision(ctx, config.CreateInput{
		ProjectID: h.projectID, EnvironmentID: h.environmentID, ConfigName: "other",
		DatabaseRefs: []paasv1beta1.DatabaseRef{{Name: "DATABASE_URL", DatabaseID: "db-0000000099", Key: paasv1beta1.DatabaseKeyURI}},
	})

	// Assert: a Database that is not in the Environment is refused.
	require.ErrorIs(t, err, config.ErrInvalidArgument)

	// Act: rotate.
	p, e, d := scope()
	rotated, err := h.server.RotateDatabaseCredentials(connecttest.WithRequest(t, ctx, asUser(&databasev1.RotateDatabaseCredentialsRequest{ProjectId: p, EnvironmentId: e, DatabaseId: d})))
	require.NoError(t, err)
	read, err := h.server.ReadDatabaseCredentials(connecttest.WithRequest(t, ctx, asUser(&databasev1.ReadDatabaseCredentialsRequest{ProjectId: p, EnvironmentId: e, DatabaseId: d})))

	// Assert: the new password is served, the old is gone, and the referencing revision is reported.
	require.NoError(t, err)
	require.NotEqual(t, "initial-password", read.GetPassword())
	require.Contains(t, read.GetUri(), read.GetPassword())
	require.Equal(t, []string{rev.Name}, rotated.GetReferencingConfigRevisions())
}

func TestDatabaseCredentials_aCallerWithoutThePermissionReadsNothing(t *testing.T) {
	// Arrange
	h := newDatabaseHarness(t, database.DefaultLimits)
	created, err := h.create(t, "orders-db")
	require.NoError(t, err)
	id := created.GetDatabaseId()
	h.cnpgCreatesCredentials(t, id)
	service := database.NewService(h.kube, staticEnvironments{info: envensure.Info{ID: h.environmentID, ProjectID: h.projectID, Name: "Prod"}})
	denied := database.NewServer(service, authztest.NewDenyAllPermissionChecker())

	// Act
	_, err = denied.ReadDatabaseCredentials(connecttest.WithRequest(t, context.Background(), asUser(&databasev1.ReadDatabaseCredentialsRequest{
		ProjectId: h.projectID, EnvironmentId: h.environmentID, DatabaseId: id,
	})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}
