package main

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/services/audit"
)

const testPruneDSN = "clickhouse://audit_prune:prunepw@localhost:9000/audit"

// setPruneEnv sets the prune Job's env for one test: a complete valid
// configuration with overrides applied last.
func setPruneEnv(t *testing.T, overrides map[string]string) {
	t.Helper()
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL": testDatabaseURL,
		"AUDIT_CLICKHOUSE_DSN":     testDSN,
	})
	vars := map[string]string{"AUDIT_CLICKHOUSE_PRUNE_DSN": testPruneDSN}
	maps.Copy(vars, overrides)
	for k, v := range vars {
		t.Setenv(k, v)
	}
}

func TestLoadPruneConfigReadsTheThreeCredentials(t *testing.T) {
	// Arrange
	setPruneEnv(t, nil)

	// Act
	cfg, err := loadPruneConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadPruneConfig: %v", err)
	}
	if cfg.DatabaseURL != testDatabaseURL || cfg.ClickHouseDSN != testDSN || cfg.ClickHousePruneDSN != testPruneDSN {
		t.Fatalf("config = %+v, want the metadata database, the runtime DSN (reads) and the prune DSN (drops)", cfg)
	}
}

func TestLoadPruneConfigRequiresEachCredential(t *testing.T) {
	for _, name := range []string{"AUDIT_ADMIN_DATABASE_URL", "AUDIT_CLICKHOUSE_DSN", "AUDIT_CLICKHOUSE_PRUNE_DSN"} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			setPruneEnv(t, nil)
			t.Setenv(name, "")

			// Act
			_, err := loadPruneConfig()

			// Assert
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("loadPruneConfig without %s = %v, want an error naming it", name, err)
			}
		})
	}
}

func TestLoadPruneConfigNeedsNeitherStorageNorASigningKey(t *testing.T) {
	// Arrange: the pruning Job holds the drop credential and must not need the archive's.
	setPruneEnv(t, nil)
	for _, name := range []string{
		"AUDIT_ADMIN_STORAGE_ADDR", "AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "AUDIT_ADMIN_HYDRA_CLIENT_SECRET", "AUDIT_ADMIN_ARCHIVE_SIGNING_KEY_FILE",
	} {
		t.Setenv(name, "")
	}

	// Act
	_, err := loadPruneConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadPruneConfig = %v, want it to need only the data stores", err)
	}
}

type fakePruneRunner struct {
	res audit.PruneResult
	err error
}

func (f fakePruneRunner) Prune(context.Context) (audit.PruneResult, error) { return f.res, f.err }

func TestPruneOnceReportsHeldPartitionsWithTheirReasonAtWarnLevel(t *testing.T) {
	// Arrange
	var logs bytes.Buffer
	runner := fakePruneRunner{res: audit.PruneResult{
		Dropped: []auditchrepo.Partition{{RetentionClass: "90d", Month: 202605}},
		Held: []audit.HeldPartition{{
			Partition: auditchrepo.Partition{RetentionClass: "90d", Month: 202606}, ProjectID: "p-stalled", Reason: "archive watermark is behind",
		}},
	}}

	// Act
	err := pruneOnce(context.Background(), observability.NewLogger(&logs), runner)

	// Assert
	if err != nil {
		t.Fatalf("pruneOnce: %v", err)
	}
	out := logs.String()
	for _, want := range []string{"202605", "p-stalled", "archive watermark is behind", "WARN"} {
		if !strings.Contains(out, want) {
			t.Fatalf("log output lacks %q:\n%s", want, out)
		}
	}
}

func TestPruneOnceLogsTheWatermarkLagOfEachHeldPartitionAndTheWorstOne(t *testing.T) {
	// Arrange: a log alert watches these fields for a stalled archive.
	var logs bytes.Buffer
	june := auditchrepo.Partition{RetentionClass: "90d", Month: 202606}
	runner := fakePruneRunner{res: audit.PruneResult{
		Held: []audit.HeldPartition{
			{Partition: june, ProjectID: "p-slow", Reason: "behind", WatermarkLag: 90 * time.Minute},
			{Partition: june, ProjectID: "p-stalled", Reason: "behind", WatermarkLag: 50 * time.Hour},
		},
	}}

	// Act
	err := pruneOnce(context.Background(), observability.NewLogger(&logs), runner)

	// Assert
	if err != nil {
		t.Fatalf("pruneOnce: %v", err)
	}
	out := logs.String()
	for _, want := range []string{`"watermark_lag_seconds":5400`, `"watermark_lag_seconds":180000`, `"max_watermark_lag_seconds":180000`} {
		if !strings.Contains(out, want) {
			t.Fatalf("log output lacks %s:\n%s", want, out)
		}
	}
}

func TestPruneOnceReturnsThePruneError(t *testing.T) {
	// Arrange
	runner := fakePruneRunner{err: errors.New("postgres down")}

	// Act
	err := pruneOnce(context.Background(), observability.NewLogger(&bytes.Buffer{}), runner)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "postgres down") {
		t.Fatalf("pruneOnce = %v, want the prune error so the Job fails and retries", err)
	}
}

func TestExecutePruneNeedsItsOwnConfig(t *testing.T) {
	// Arrange
	setPruneEnv(t, map[string]string{"AUDIT_CLICKHOUSE_PRUNE_DSN": ""})

	// Act
	err := execute(context.Background(), observability.NewLogger(&bytes.Buffer{}), []string{"prune"})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "AUDIT_CLICKHOUSE_PRUNE_DSN") {
		t.Fatalf("execute(prune) = %v, want a missing AUDIT_CLICKHOUSE_PRUNE_DSN error", err)
	}
}

func TestExecutePruneRefusesExtraArguments(t *testing.T) {
	// Arrange
	setPruneEnv(t, nil)

	// Act
	err := execute(context.Background(), observability.NewLogger(&bytes.Buffer{}), []string{"prune", "--force"})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("execute(prune --force) = %v, want a usage error", err)
	}
}
