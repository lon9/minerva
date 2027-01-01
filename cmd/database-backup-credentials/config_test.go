package main

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/require"
)

func env(overrides map[string]string) func(string) string {
	base := map[string]string{
		"DATABASE_BACKUP_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR": "storage-admin.paas-storage.svc:8102",
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_TOKEN_URL":             "http://hydra.example/oauth2/token",
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_ID":             "cid",
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_SECRET":         "csecret",
		"PLATFORM_DATABASE_BACKUP_OBJECT_STORE":                   "database-backups",
		"PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET":             "database-backup-s3",
	}
	maps.Copy(base, overrides)
	return func(k string) string { return base[k] }
}

func TestLoadConfig_readsTheWiring(t *testing.T) {
	// Act
	cfg, err := loadConfig(env(nil))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "storage-admin.paas-storage.svc:8102", cfg.StoragePlatformAdminAddr)
	require.Equal(t, "http://hydra.example/oauth2/token", cfg.HydraTokenURL)
	require.Equal(t, "cid", cfg.HydraClientID)
	require.Equal(t, "csecret", cfg.HydraClientSecret)
	require.Equal(t, "database-backups", cfg.ObjectStoreName)
	require.Equal(t, "database-backup-s3", cfg.SecretName)
	require.Equal(t, defaultHealthAddr, cfg.HealthAddr)
}

func TestLoadConfig_namesEveryMissingVariable(t *testing.T) {
	for _, name := range []string{
		"DATABASE_BACKUP_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR",
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_TOKEN_URL",
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_ID",
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_SECRET",
		"PLATFORM_DATABASE_BACKUP_OBJECT_STORE",
		"PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := loadConfig(env(map[string]string{name: ""}))

			require.ErrorContains(t, err, name)
		})
	}
}

func TestLoadConfig_rejectsAURLWhereAHostPortIsExpected(t *testing.T) {
	_, err := loadConfig(env(map[string]string{"DATABASE_BACKUP_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR": "http://storage-admin:8102"}))

	require.ErrorContains(t, err, "host:port")
}

func TestLoadConfig_rejectsANonHTTPTokenURL(t *testing.T) {
	_, err := loadConfig(env(map[string]string{"DATABASE_BACKUP_CREDENTIALS_HYDRA_TOKEN_URL": "hydra:4444"}))

	require.ErrorContains(t, err, "DATABASE_BACKUP_CREDENTIALS_HYDRA_TOKEN_URL")
}

func TestLoadConfig_rejectsNamesThatAreNotKubernetesNames(t *testing.T) {
	_, err := loadConfig(env(map[string]string{"PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET": "Not A Name"}))

	require.ErrorContains(t, err, "PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET")
}

func TestLoadConfig_honoursTheHealthAddress(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{"DATABASE_BACKUP_CREDENTIALS_HEALTH_ADDR": ":9000"}))

	require.NoError(t, err)
	require.Equal(t, ":9000", cfg.HealthAddr)
}

func TestLoadConfig_readsThePlatformCAFile(t *testing.T) {
	// Act
	cfg, err := loadConfig(env(map[string]string{"DATABASE_BACKUP_CREDENTIALS_PLATFORM_CA_FILE": "/etc/minerva/platform-ca/ca.crt"}))

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PlatformCAFile != "/etc/minerva/platform-ca/ca.crt" {
		t.Errorf("PlatformCAFile = %q", cfg.PlatformCAFile)
	}
}
