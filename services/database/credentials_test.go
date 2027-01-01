package database_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/database"
)

const (
	oldPassword = "old-password-1"
	testHost    = "db-0000000001-rw.env-env-uuid-1.svc"
)

// readyDatabase is a Database whose endpoint is published.
func readyDatabase() *paasv1beta1.Database {
	return existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		d.Status.Endpoint = &paasv1beta1.DatabaseEndpoint{Host: testHost, Port: 5432}
	})
}

// appSecret is what CNPG generates as <name>-app.
func appSecret(password string) *corev1.Secret {
	return &corev1.Secret{
		Name: dbID(1) + "-app", Namespace: testNS,
		Type: corev1.SecretTypeBasicAuth,
		Data: map[string][]byte{
			"username": []byte("app"), "password": []byte(password),
			"host": []byte(dbID(1) + "-rw"), "port": []byte("5432"), "dbname": []byte("app"),
			"uri":      []byte("postgresql://app:" + password + "@" + dbID(1) + "-rw.env-env-uuid-1:5432/app"),
			"jdbc-uri": []byte("jdbc:postgresql://" + dbID(1) + "-rw.env-env-uuid-1:5432/app?password=" + password + "&user=app"),
			"pgpass":   []byte(dbID(1) + "-rw:5432:app:app:" + password),
		},
	}
}

func caSecret() *corev1.Secret {
	return &corev1.Secret{
		Name: dbID(1) + "-ca", Namespace: testNS,
		Data: map[string][]byte{"ca.crt": []byte("-----BEGIN CERTIFICATE-----\nCA\n-----END CERTIFICATE-----\n")},
	}
}

func credentialsClient(t *testing.T, extra ...client.Object) client.Client {
	t.Helper()
	return newClient(t, append([]client.Object{readyEnvironment(testProject), readyDatabase(), appSecret(oldPassword), caSecret()}, extra...)...)
}

func getSecret(t *testing.T, c client.Client, name string) *corev1.Secret {
	t.Helper()
	var s corev1.Secret
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: testNS, Name: name}, &s))
	return &s
}

func TestGetConnectionInfo_ReturnsEverythingButThePassword(t *testing.T) {
	// Arrange
	svc := newService(t, credentialsClient(t))

	// Act
	info, err := svc.GetConnectionInfo(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, database.ConnectionInfo{
		Host: testHost, Port: 5432, DBName: "app", User: "app",
		CACert: "-----BEGIN CERTIFICATE-----\nCA\n-----END CERTIFICATE-----\n",
		URI:    "postgresql://app@" + testHost + ":5432/app?sslmode=verify-full",
	}, info)
	require.NotContains(t, info.URI, oldPassword)
}

func TestGetConnectionInfo_IsUnavailableUntilTheEndpointAndCAExist(t *testing.T) {
	cases := map[string][]client.Object{
		"endpoint not published yet": {readyEnvironment(testProject), existingDatabase(1, "orders-db"), caSecret()},
		"CA secret not created yet":  {readyEnvironment(testProject), readyDatabase()},
	}
	for name, objs := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			svc := newService(t, newClient(t, objs...))

			// Act
			_, err := svc.GetConnectionInfo(context.Background(), testProject, testEnvID, dbID(1))

			// Assert
			require.ErrorIs(t, err, database.ErrCredentialsUnavailable)
		})
	}
}

func TestCredentialsOperations_HideDatabasesOfOtherProjectsAndMissingOnes(t *testing.T) {
	// Arrange: the environment belongs to another project.
	svc := newService(t, newClient(t, readyEnvironment("proj-other"), readyDatabase(), appSecret(oldPassword), caSecret()))
	ctx := context.Background()

	// Act
	_, info := svc.GetConnectionInfo(ctx, testProject, testEnvID, dbID(1))
	_, read := svc.ReadDatabaseCredentials(ctx, testProject, testEnvID, dbID(1))
	rotate := svc.RotateDatabaseCredentials(ctx, testProject, testEnvID, dbID(1))

	// Assert
	require.ErrorIs(t, info, database.ErrDatabaseNotFound)
	require.ErrorIs(t, read, database.ErrDatabaseNotFound)
	require.ErrorIs(t, rotate, database.ErrDatabaseNotFound)
}

func TestReadDatabaseCredentials_ReturnsThePasswordAndAURIThatEmbedsIt(t *testing.T) {
	// Arrange
	svc := newService(t, credentialsClient(t))

	// Act
	creds, err := svc.ReadDatabaseCredentials(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, database.Credentials{
		User: "app", Password: oldPassword,
		URI: "postgresql://app:" + oldPassword + "@" + testHost + ":5432/app?sslmode=verify-full",
	}, creds)
}

func TestReadDatabaseCredentials_IsUnavailableWhileTheSecretDoesNotExist(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment(testProject), readyDatabase()))

	// Act
	_, err := svc.ReadDatabaseCredentials(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.ErrorIs(t, err, database.ErrCredentialsUnavailable)
}

func TestRotateDatabaseCredentials_ReplacesThePasswordEverywhereTheSecretRepeatsIt(t *testing.T) {
	// Arrange
	c := credentialsClient(t)
	svc := newService(t, c)

	// Act
	err := svc.RotateDatabaseCredentials(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	got := getSecret(t, c, dbID(1)+"-app")
	password := string(got.Data["password"])
	require.NotEqual(t, oldPassword, password)
	require.GreaterOrEqual(t, len(password), 32)
	require.Equal(t, "postgresql://app:"+password+"@"+dbID(1)+"-rw.env-env-uuid-1:5432/app", string(got.Data["uri"]))
	require.Equal(t, "jdbc:postgresql://"+dbID(1)+"-rw.env-env-uuid-1:5432/app?password="+password+"&user=app", string(got.Data["jdbc-uri"]))
	require.Equal(t, dbID(1)+"-rw:5432:app:app:"+password, string(got.Data["pgpass"]))
	for key, value := range got.Data {
		require.NotContains(t, string(value), oldPassword, "key %s still holds the old password", key)
	}
	require.Equal(t, "app", string(got.Data["username"]))
}

func TestRotateDatabaseCredentials_GivesEachRotationADifferentPassword(t *testing.T) {
	// Arrange
	c := credentialsClient(t)
	svc := newService(t, c)
	ctx := context.Background()

	// Act
	require.NoError(t, svc.RotateDatabaseCredentials(ctx, testProject, testEnvID, dbID(1)))
	first := string(getSecret(t, c, dbID(1)+"-app").Data["password"])
	require.NoError(t, svc.RotateDatabaseCredentials(ctx, testProject, testEnvID, dbID(1)))
	second := string(getSecret(t, c, dbID(1)+"-app").Data["password"])

	// Assert
	require.NotEqual(t, first, second)
}

func TestRotateDatabaseCredentials_IsUnavailableWhileTheSecretDoesNotExist(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment(testProject), readyDatabase()))

	// Act
	err := svc.RotateDatabaseCredentials(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.ErrorIs(t, err, database.ErrCredentialsUnavailable)
}

func configRevisionRefering(name string, databaseIDs ...string) *paasv1beta1.ConfigRevision {
	rev := &paasv1beta1.ConfigRevision{Name: name, Namespace: testNS}
	for i, id := range databaseIDs {
		rev.Spec.DatabaseRefs = append(rev.Spec.DatabaseRefs, paasv1beta1.DatabaseRef{
			Name: "DB_" + strings.Repeat("X", i+1), DatabaseID: id, Key: paasv1beta1.DatabaseKeyURI,
		})
	}
	return rev
}

func TestReferencingConfigRevisions_ListsOnlyRevisionsThatPointAtTheDatabaseInNameOrder(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment(testProject),
		configRevisionRefering("zeta-1", dbID(1)),
		configRevisionRefering("alpha-2", dbID(2), dbID(1)),
		configRevisionRefering("other-1", dbID(2)),
		configRevisionRefering("plain-1"),
	))

	// Act
	got, err := svc.ReferencingConfigRevisions(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"alpha-2", "zeta-1"}, got)
}

func TestReferencingConfigRevisions_IsEmptyForAnEnvironmentOfAnotherProject(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment("proj-other"), configRevisionRefering("zeta-1", dbID(1))))

	// Act
	_, err := svc.ReferencingConfigRevisions(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.Error(t, err)
}
