package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadOrchestratorConfig_databaseIsOptionalAndOffByDefault(t *testing.T) {
	// Act
	cfg, err := loadOrchestratorConfig(envFrom(completeEnv()))

	// Assert
	require.NoError(t, err)
	require.False(t, cfg.DatabaseEnabled)
	require.Empty(t, cfg.DatabaseBackupObjectStore)
}

func TestLoadOrchestratorConfig_readsTheDatabaseSettings(t *testing.T) {
	// Arrange
	env := completeEnv()
	env["PLATFORM_DATABASE_ENABLED"] = "true"
	env["PLATFORM_DATABASE_IMAGE_REPOSITORY"] = "registry.example/postgres"
	env["PLATFORM_DATABASE_REQUIRE_ANTI_AFFINITY"] = "true"
	env["PLATFORM_DATABASE_OPERATOR_NAMESPACE"] = "cnpg"
	env["PLATFORM_DATABASE_BACKUP_OBJECT_STORE"] = "database-backups"
	env["PLATFORM_DATABASE_BACKUP_BUCKET"] = "sys-database-backups"
	env["PLATFORM_DATABASE_BACKUP_ENDPOINT_URL"] = "http://seaweedfs-s3.paas-storage.svc:8333"
	env["PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET"] = "database-backup-s3"

	// Act
	cfg, err := loadOrchestratorConfig(envFrom(env))

	// Assert
	require.NoError(t, err)
	require.True(t, cfg.DatabaseEnabled)
	require.Equal(t, "registry.example/postgres", cfg.DatabaseImageRepository)
	require.True(t, cfg.DatabaseRequireAntiAffinity)
	require.Equal(t, "cnpg", cfg.DatabaseOperatorNamespace)
	require.Equal(t, "database-backups", cfg.DatabaseBackupObjectStore)
	require.Equal(t, "sys-database-backups", cfg.DatabaseBackupBucket)
	require.Equal(t, "http://seaweedfs-s3.paas-storage.svc:8333", cfg.DatabaseBackupEndpointURL)
	require.Equal(t, "database-backup-s3", cfg.DatabaseBackupCredentialsSecret)
}

func TestLoadOrchestratorConfig_anObjectStoreNeedsItsEndpointAndCredentials(t *testing.T) {
	for _, missing := range []string{"PLATFORM_DATABASE_BACKUP_ENDPOINT_URL", "PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET"} {
		t.Run(missing, func(t *testing.T) {
			// Arrange
			env := completeEnv()
			env["PLATFORM_DATABASE_BACKUP_OBJECT_STORE"] = "database-backups"
			env["PLATFORM_DATABASE_BACKUP_ENDPOINT_URL"] = "http://s3"
			env["PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET"] = "creds"
			delete(env, missing)

			// Act
			_, err := loadOrchestratorConfig(envFrom(env))

			// Assert
			require.Error(t, err)
		})
	}
}

func TestLoadOrchestratorConfig_rejectsAnUnparsableDatabaseFlag(t *testing.T) {
	for _, key := range []string{"PLATFORM_DATABASE_ENABLED", "PLATFORM_DATABASE_REQUIRE_ANTI_AFFINITY"} {
		t.Run(key, func(t *testing.T) {
			env := completeEnv()
			env[key] = "maybe"

			_, err := loadOrchestratorConfig(envFrom(env))

			require.ErrorContains(t, err, key)
		})
	}
}

func TestCRDMetricKindsAlwaysCountsDatabases(t *testing.T) {
	// Database is a paas CRD, installed with the rest, so it needs no flag.
	for _, knative := range []bool{false, true} {
		found := false
		for _, k := range crdMetricKinds(knative) {
			found = found || k.Name == "Database"
		}
		require.True(t, found, "knative=%v", knative)
	}
}
