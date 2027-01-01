package main

import (
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func requiredEnv(extra map[string]string) map[string]string {
	env := map[string]string{
		"PUBSUB_ADMIN_DATABASE_URL":      "postgres://localhost/pubsub",
		"PUBSUB_ADMIN_NATS_URL":          "nats://localhost:4222",
		"PUBSUB_ADMIN_NATS_SYSTEM_CREDS": "/etc/pubsub/sys.creds",
		"PUBSUB_ADMIN_PUBLIC_NATS_URL":   "tls://nats.minerva.example:4222",
	}
	maps.Copy(env, extra)
	return env
}

func TestLoadConfig_RequiresDatabaseAndNATSVariables(t *testing.T) {
	// Act
	_, err := loadConfig(envFrom(map[string]string{}))

	// Assert
	require.Error(t, err)
	for _, name := range []string{
		"PUBSUB_ADMIN_DATABASE_URL", "PUBSUB_ADMIN_NATS_URL",
		"PUBSUB_ADMIN_NATS_SYSTEM_CREDS", "PUBSUB_ADMIN_PUBLIC_NATS_URL",
	} {
		require.ErrorContains(t, err, name)
	}
}

func TestLoadConfig_AppliesDefaults(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(nil)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":8113", cfg.HTTPAddr)
	require.Equal(t, ":8114", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "operator", cfg.OperatorKeyRef)
	require.Equal(t, 20*time.Second, cfg.ShutdownTimeout)
	require.Positive(t, cfg.DatabaseMaxConns)
	require.Positive(t, cfg.Quota.MaxTopics)
	require.Positive(t, cfg.Quota.MaxSubscriptions)
	require.Positive(t, cfg.AccountLimits.MaxStreams)
}

func TestLoadConfig_AccountCapsFollowTheQuota(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"PUBSUB_ADMIN_MAX_TOPICS": "7", "PUBSUB_ADMIN_MAX_SUBSCRIPTIONS": "11",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, 7, cfg.Quota.MaxTopics)
	require.Equal(t, 11, cfg.Quota.MaxSubscriptions)
	require.EqualValues(t, 7, cfg.AccountLimits.MaxStreams)
	require.EqualValues(t, 11, cfg.AccountLimits.MaxConsumers)
}

func TestLoadConfig_RejectsNonPositiveNumbers(t *testing.T) {
	for _, tc := range []struct{ key, val string }{
		{"PUBSUB_ADMIN_MAX_TOPICS", "0"},
		{"PUBSUB_ADMIN_MAX_SUBSCRIPTIONS", "x"},
		{"PUBSUB_ADMIN_SHUTDOWN_TIMEOUT", "-1s"},
		{"PUBSUB_ADMIN_DATABASE_MAX_CONNS", "0"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			// Act
			_, err := loadConfig(envFrom(requiredEnv(map[string]string{tc.key: tc.val})))

			// Assert
			require.ErrorContains(t, err, tc.key)
		})
	}
}

func TestLoadConfig_AuditIsOffByDefaultAndUsesThePubsubSourceService(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(nil)))

	// Assert
	require.NoError(t, err)
	require.Empty(t, cfg.AuditWriterAddr)
	require.Equal(t, "pubsub", cfg.AuditSourceService)
}

func TestLoadConfig_RejectsAnInvalidAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	// Act
	_, errOff := loadConfig(envFrom(requiredEnv(map[string]string{"PUBSUB_ADMIN_AUDIT_SOURCE_SERVICE": "Bad_Name"})))
	_, errOn := loadConfig(envFrom(requiredEnv(map[string]string{
		"PUBSUB_ADMIN_AUDIT_WRITER_ADDR": "localhost:9100", "PUBSUB_ADMIN_AUDIT_SOURCE_SERVICE": "Bad_Name",
	})))

	// Assert
	require.NoError(t, errOff)
	require.ErrorContains(t, errOn, "PUBSUB_ADMIN_AUDIT_SOURCE_SERVICE")
}

func TestLoadConfig_NotificationsAreOffByDefaultAndUseThePubsubSourceService(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(nil)))

	// Assert
	require.NoError(t, err)
	require.Empty(t, cfg.NotificationWorkerAddr)
	require.Equal(t, "pubsub", cfg.NotificationSourceService)
}

func TestLoadConfig_RejectsAnInvalidNotificationSourceServiceOnlyWhenNotificationsAreOn(t *testing.T) {
	// Act
	_, errOff := loadConfig(envFrom(requiredEnv(map[string]string{"PUBSUB_ADMIN_NOTIFICATION_SOURCE_SERVICE": "Bad_Name"})))
	_, errOn := loadConfig(envFrom(requiredEnv(map[string]string{
		"PUBSUB_ADMIN_NOTIFICATION_WORKER_ADDR": "localhost:9200", "PUBSUB_ADMIN_NOTIFICATION_SOURCE_SERVICE": "Bad_Name",
	})))

	// Assert
	require.NoError(t, errOff)
	require.ErrorContains(t, errOn, "PUBSUB_ADMIN_NOTIFICATION_SOURCE_SERVICE")
}

func TestLoadConfig_StreamReplicasDefaultToTheTenantClusterAndCanBeLoweredForASingleNode(t *testing.T) {
	// Act
	def, errDefault := loadConfig(envFrom(requiredEnv(nil)))
	single, errSingle := loadConfig(envFrom(requiredEnv(map[string]string{"PUBSUB_ADMIN_NATS_REPLICAS": "1"})))

	// Assert
	require.NoError(t, errDefault)
	require.Zero(t, def.NATSReplicas, "zero keeps the backend default (3 replicas)")
	require.NoError(t, errSingle)
	require.Equal(t, 1, single.NATSReplicas)
}

func TestLoadConfig_RejectsANonPositiveStreamReplicaCount(t *testing.T) {
	for _, v := range []string{"0", "-1", "many"} {
		// Act
		_, err := loadConfig(envFrom(requiredEnv(map[string]string{"PUBSUB_ADMIN_NATS_REPLICAS": v})))

		// Assert
		require.ErrorContains(t, err, "PUBSUB_ADMIN_NATS_REPLICAS", v)
	}
}

func TestLoadConfig_AccountStorageCapIsConfigurable(t *testing.T) {
	def, err := loadConfig(envFrom(requiredEnv(nil)))
	require.NoError(t, err)
	require.EqualValues(t, 10<<30, def.AccountMaxDiskBytes)

	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{"PUBSUB_ADMIN_ACCOUNT_MAX_DISK_BYTES": "2147483648"})))
	require.NoError(t, err)
	require.EqualValues(t, 2<<30, cfg.AccountMaxDiskBytes)

	// The quota counts every replica: below one default Topic on each, a CreateTopic without
	// max_bytes could never succeed. Unset NATS replicas means 3.
	for _, c := range []struct{ replicas, tooSmall, smallest string }{
		{"", "201326591", "201326592"},
		{"1", "67108863", "67108864"},
	} {
		env := map[string]string{"PUBSUB_ADMIN_NATS_REPLICAS": c.replicas}
		for _, bad := range []string{"0", "x", c.tooSmall} {
			env["PUBSUB_ADMIN_ACCOUNT_MAX_DISK_BYTES"] = bad
			_, err := loadConfig(envFrom(requiredEnv(env)))
			require.ErrorContains(t, err, "PUBSUB_ADMIN_ACCOUNT_MAX_DISK_BYTES", bad)
		}
		env["PUBSUB_ADMIN_ACCOUNT_MAX_DISK_BYTES"] = c.smallest
		_, err := loadConfig(envFrom(requiredEnv(env)))
		require.NoError(t, err, c.replicas)
	}
}
