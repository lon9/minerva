package stackvalues

import (
	"regexp"
	"strings"
	"testing"
)

// DEV_PG_POOLER=1 puts PgBouncer in front of the platform Postgres (the postgres chart's `pooler`).
// Services read their DSN from a Secret, so switching is two things that must move together: the
// postgres release enables the Pooler, and the DSNs name its Service. If only the second happened
// every service would dial a Service that does not exist.

func TestPgPoolerSwitchesTheDSNHostAndEnablesThePoolerTogether(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "stack.sh")

	// Act
	hostSwitch := regexp.MustCompile(`(?s)DEV_PG_POOLER.*postgres-pooler-rw\.postgres\.svc\.cluster\.local:5432`)
	overlay := regexp.MustCompile(`(?s)write_postgres_pooler_overlay\(\).*pooler:\\n\s*enabled: true`)

	// Assert
	if !hostSwitch.MatchString(script) {
		t.Error("stack.sh must point PG_HOST at postgres-pooler-rw when DEV_PG_POOLER is set")
	}
	if !overlay.MatchString(script) {
		t.Error("stack.sh must write a postgres overlay that enables the pooler when DEV_PG_POOLER is set")
	}
	if !regexp.MustCompile(`(?m)^\s*write_postgres_pooler_overlay\s*$`).MatchString(script) {
		t.Error("up() must call write_postgres_pooler_overlay before the releases are installed")
	}
}

// The chart enables the session Pooler by default (OPS-06), so without the switch the overlay must
// turn it off explicitly; otherwise the memory-tight Kind stack would run a Pooler nothing uses.
func TestPgPoolerOverlayDisablesThePoolerWhenTheSwitchIsOff(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "stack.sh")

	// Act
	i := strings.Index(script, "write_postgres_pooler_overlay()")
	if i < 0 {
		t.Fatal("stack.sh must define write_postgres_pooler_overlay")
	}
	end := min(i+600, len(script))

	// Assert
	if !strings.Contains(script[i:end], `pooler:\n  enabled: false`) {
		t.Error("write_postgres_pooler_overlay must write `pooler.enabled: false` when DEV_PG_POOLER is unset")
	}
}

// The dev pooler stays in session mode: notification holds LISTEN connections and migrations take
// advisory locks, neither of which survives transaction pooling.
func TestPgPoolerStaysInSessionMode(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "stack.sh")

	// Act & Assert
	if strings.Contains(script, "poolMode: transaction") {
		t.Error("dev must not use transaction pooling: notification's LISTEN would break")
	}
}

// DEV_PG_TX_POOLER=1 is the transaction-mode pilot (scalability-design 4.2): only iam-authz, which
// uses no LISTEN, advisory lock or SET, dials the tx Pooler. The pieces must move together: the
// postgres release enables the second Pooler, iam-authz gets its own DSN Secret naming that
// Service with cache_describe, and iam-admin keeps the shared session-side Secret.
func TestTxPoolerPilotWiresOnlyIamAuthzToTheTransactionPooler(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "stack.sh")

	// Act
	txOverlay := regexp.MustCompile(`(?s)write_postgres_pooler_overlay\(\).*transaction:\\n\s*enabled: true`)
	dsn := regexp.MustCompile(`(?s)DEV_PG_TX_POOLER.*postgres-pooler-tx-rw\.postgres\.svc\.cluster\.local:5432.*default_query_exec_mode=cache_describe`)
	secret := regexp.MustCompile(`ensure_secret iam iam-authz-database`)
	authzOverlay := regexp.MustCompile(`(?s)write_iam_authz_database_overlay\(\).*iam-authz-database`)

	// Assert
	if !txOverlay.MatchString(script) {
		t.Error("the postgres overlay must enable pooler.transaction when DEV_PG_TX_POOLER is set")
	}
	if !dsn.MatchString(script) {
		t.Error("the tx DSN must name postgres-pooler-tx-rw and set default_query_exec_mode=cache_describe")
	}
	if !secret.MatchString(script) {
		t.Error("iam-authz needs its own iam-authz-database Secret so iam-admin stays on the session pooler")
	}
	if !authzOverlay.MatchString(script) {
		t.Error("an iam-authz overlay must point database.urlSecretRef at iam-authz-database")
	}
	if !strings.Contains(script, "write_iam_authz_database_overlay\n") {
		t.Error("up() must call write_iam_authz_database_overlay")
	}
}

// With the Pooler on, notification-admin's LISTEN session must bypass it (scalability-design 4.2):
// a dedicated Secret holds the direct primary (`postgres-rw`) DSN, and an overlay points
// database.listenUrlSecretRef at it. Both must move with DEV_PG_POOLER and vanish without it.
func TestNotificationAdminListensOnTheDirectPrimaryWhenThePoolerIsOn(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "stack.sh")

	// Act
	secret := regexp.MustCompile(`(?s)DEV_PG_POOLER.*ensure_secret notification notification-listen-database "url=\$\(pg_direct_dsn notification\)"`)
	direct := regexp.MustCompile(`pg_direct_dsn\(\) \{ echo "postgres://\$1:\$\(secret_value "pg-\$1"\)@postgres-rw\.postgres\.svc\.cluster\.local:5432/`)
	overlay := regexp.MustCompile(`(?s)write_notification_listen_overlay\(\).*rm -f.*listenUrlSecretRef:\s*\{name: notification-listen-database, key: url\}`)

	// Assert
	if !direct.MatchString(script) {
		t.Error("pg_direct_dsn must name postgres-rw, never a Pooler")
	}
	if !secret.MatchString(script) {
		t.Error("provision_secrets must create notification-listen-database only when DEV_PG_POOLER is set")
	}
	if !overlay.MatchString(script) {
		t.Error("write_notification_listen_overlay must remove the overlay when off and set listenUrlSecretRef when on")
	}
	if !strings.Contains(script, "write_notification_listen_overlay\n") {
		t.Error("up() must call write_notification_listen_overlay")
	}
}

// The services that migrate in their own Job (golang-migrate takes a session advisory lock) can sit on the tx
// Pooler only if their migration keeps a session-side DSN: runtime reads <db>-tx-database, migrate
// reads the session <db>-database. The overlay and the Secret must exist together and vanish together.
func TestTxPoolerSelfMigratingServicesKeepASessionMigrateURL(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "stack.sh")

	// Act / Assert
	for _, want := range []string{
		`"organization-admin organization organization migrationJob"`,
		`"ai-admin ai ai migrationJob"`,
		`"routing-admin routing routing migrationJobConfig"`,
		`"pubsub-admin pubsub pubsub migrationJobConfig"`,
		`"iam-admin iam iam migrationJob"`,
		`migrationJob:\n  databaseUrlSecretRef: {name: %s-database, key: url}`,
		`ensure_secret "$ns" "$db-tx-database" "url=$(pg_tx_dsn "$db")"`,
		`config:\n  databaseURLSecretRef: {name: %s-tx-database, key: url}\nmigrationJob:\n  databaseUrlSecretRef: {name: %s-database, key: url}`,
		"write_tx_database_overlays\n",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("stack.sh lacks %q", want)
		}
	}
	if !regexp.MustCompile(`(?s)write_tx_database_overlays\(\).*rm -f "\$out"`).MatchString(script) {
		t.Error("the overlay must be removed when DEV_PG_TX_POOLER is off")
	}
}

// audit-writer only reads retention policies from Postgres: no migration, advisory lock, LISTEN or
// SET. It moves to the tx Pooler by its runtime DSN alone (kind runtimeOnly), with no migrate URL
// (its chart has none); audit-admin keeps the session <db>-database Secret.
func TestTxPoolerRuntimeOnlyServicesGetNoMigrateURL(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "stack.sh")

	// Act / Assert
	for _, want := range []string{
		`"audit-writer audit audit runtimeOnly"`,
		`runtimeOnly`,
		`database:\n  urlSecretRef: {name: %s-tx-database, key: url}\n' "$db" >"$out"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("stack.sh lacks %q", want)
		}
	}
}

// Hydra reads its DSN from a `dsn` key and migrates in a separate Job, so on the tx Pooler the
// serving Pods take <db>-tx-database while only the migrate Job keeps the session hydra-database.
func TestTxPoolerHydraKeepsASessionDSNForItsMigrateJob(t *testing.T) {
	// Arrange
	script := readClusterFile(t, "stack.sh")

	// Act / Assert
	for _, want := range []string{
		`"hydra hydra hydra hydraDsn"`,
		`database:\n  dsnSecretRef: {name: %s-tx-database, key: url}\nmigrationJob:\n  dsnSecretRef: {name: %s-database, key: dsn}`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("stack.sh lacks %q", want)
		}
	}
}
