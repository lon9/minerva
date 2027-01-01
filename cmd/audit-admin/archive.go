package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/auditch"
	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/auditarchive"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/svcauth"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/audit"
)

const (
	// archiveMaxConns: one connection for the metadata work, one for the
	// per-project advisory lock, which is held for the whole run.
	archiveMaxConns = 3

	// defaultArchiveMargin matches services/audit's default and the design's
	// provisional safety margin (audit-log-design.md 4.5節).
	defaultArchiveMargin = 10 * time.Minute
)

// archiveJobConfig is the `audit-admin archive` Job's wiring. Like
// migrateConfig it is separate from config: this Job alone holds the signing
// key and the Storage credentials, and needs no HTTP address or authz endpoint.
type archiveJobConfig struct {
	// DatabaseURL (AUDIT_ADMIN_DATABASE_URL) and ClickHouseDSN
	// (AUDIT_CLICKHOUSE_DSN) are the runtime credentials: the job only reads
	// events and writes archive-run metadata. Neither may be logged.
	DatabaseURL   string
	ClickHouseDSN string

	// Archive is the Storage/IAM/Hydra wiring, all of it required here.
	Archive archiveConfig

	// SigningKeyFile (AUDIT_ADMIN_ARCHIVE_SIGNING_KEY_FILE) is the PKCS#8 PEM
	// Ed25519 key that signs manifests, mounted from a K8s Secret into this Job
	// only (audit-log-implementation-todo.md Phase 7, 2026-10-03 decision).
	SigningKeyFile string

	// S3Endpoint (AUDIT_ADMIN_ARCHIVE_S3_ENDPOINT) is used when Storage does not
	// return a public endpoint with the credentials.
	S3Endpoint string

	// Margin (AUDIT_ADMIN_ARCHIVE_MARGIN) is how far behind now the watermark trails.
	Margin time.Duration
}

func loadArchiveConfig() (archiveJobConfig, error) {
	cfg := archiveJobConfig{
		DatabaseURL:   os.Getenv("AUDIT_ADMIN_DATABASE_URL"),
		ClickHouseDSN: os.Getenv("AUDIT_CLICKHOUSE_DSN"),
		Archive: archiveConfig{
			StorageAddr:          os.Getenv("AUDIT_ADMIN_STORAGE_ADDR"),
			IAMPlatformAdminAddr: os.Getenv("AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
			HydraTokenURL:        os.Getenv("AUDIT_ADMIN_HYDRA_TOKEN_URL"),
			HydraClientID:        os.Getenv("AUDIT_ADMIN_HYDRA_CLIENT_ID"),
			HydraClientSecret:    os.Getenv("AUDIT_ADMIN_HYDRA_CLIENT_SECRET"),
		},
		SigningKeyFile: os.Getenv("AUDIT_ADMIN_ARCHIVE_SIGNING_KEY_FILE"),
		S3Endpoint:     os.Getenv("AUDIT_ADMIN_ARCHIVE_S3_ENDPOINT"),
	}
	if err := requireEnv(
		envVar{"AUDIT_ADMIN_DATABASE_URL", cfg.DatabaseURL},
		envVar{"AUDIT_CLICKHOUSE_DSN", cfg.ClickHouseDSN},
		envVar{"AUDIT_ADMIN_STORAGE_ADDR", cfg.Archive.StorageAddr},
		envVar{"AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR", cfg.Archive.IAMPlatformAdminAddr},
		envVar{"AUDIT_ADMIN_HYDRA_TOKEN_URL", cfg.Archive.HydraTokenURL},
		envVar{"AUDIT_ADMIN_HYDRA_CLIENT_ID", cfg.Archive.HydraClientID},
		envVar{"AUDIT_ADMIN_HYDRA_CLIENT_SECRET", cfg.Archive.HydraClientSecret},
		envVar{"AUDIT_ADMIN_ARCHIVE_SIGNING_KEY_FILE", cfg.SigningKeyFile},
	); err != nil {
		return archiveJobConfig{}, err
	}
	margin, err := envPositiveDuration("AUDIT_ADMIN_ARCHIVE_MARGIN", defaultArchiveMargin)
	if err != nil {
		return archiveJobConfig{}, fmt.Errorf("audit-admin: %w", err)
	}
	cfg.Margin = margin
	return cfg, nil
}

// loadSigner reads the manifest signing key. The error names the path but never
// the key material.
func loadSigner(path string) (*auditarchive.Ed25519Signer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("audit-admin: read archive signing key %s: %w", path, err)
	}
	signer, err := auditarchive.ParseSignerPEM(data)
	if err != nil {
		return nil, fmt.Errorf("audit-admin: archive signing key %s: %w", path, err)
	}
	return signer, nil
}

// policyLister lists the projects whose archive is on.
// *auditrepo.RetentionPolicyRepository satisfies it.
type policyLister interface {
	ListArchiveEnabled(ctx context.Context) ([]auditrepo.RetentionPolicy, error)
}

// projectArchiver archives one project into the bucket its current policy
// names. *audit.Archiver satisfies it.
type projectArchiver interface {
	ArchiveProject(ctx context.Context, projectID string) (audit.ArchiveResult, error)
}

// archiveAll archives every project that has archive enabled. A
// project whose lock another job holds is skipped, which is expected under
// overlapping schedules. A failing project does not stop the others; all
// failures are returned together so the Job is marked failed and retried, and
// the failed run's range is picked up by the next run.
func archiveAll(ctx context.Context, logger *slog.Logger, lister policyLister, archiver projectArchiver) error {
	policies, err := lister.ListArchiveEnabled(ctx)
	if err != nil {
		return fmt.Errorf("audit-admin archive: list archive-enabled projects: %w", err)
	}
	var failures []error
	for _, p := range policies {
		res, err := archiver.ArchiveProject(ctx, p.ProjectID)
		switch {
		case errors.Is(err, audit.ErrArchiveBusy):
			logger.InfoContext(ctx, "audit-admin archive: project already being archived, skipping", "project_id", p.ProjectID)
		case err != nil:
			logger.ErrorContext(ctx, "audit-admin archive: project failed", "project_id", p.ProjectID, "error", err)
			failures = append(failures, fmt.Errorf("project %s: %w", p.ProjectID, err))
		case res.Skipped:
			logger.InfoContext(ctx, "audit-admin archive: project skipped", "project_id", p.ProjectID, "reason", res.SkipReason, "watermark", res.Watermark)
		default:
			logger.InfoContext(ctx, "audit-admin archive: project archived", "project_id", p.ProjectID,
				"run_id", res.RunID, "events", res.Events, "objects", len(res.Objects), "watermark", res.Watermark)
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("audit-admin archive: %d of %d projects failed: %w", len(failures), len(policies), errors.Join(failures...))
	}
	return nil
}

// runArchive is the `audit-admin archive` Job: it exports each archive-enabled
// project's new events to its bucket as signed, chained batches
// (audit-log-design.md 4.5節). It stays away from observability.Init like
// migrate: it is a short-lived Job whose errors are returned to main.
func runArchive(ctx context.Context, logger *slog.Logger, cfg archiveJobConfig) error {
	signer, err := loadSigner(cfg.SigningKeyFile)
	if err != nil {
		return err
	}

	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, archiveMaxConns, "audit-admin")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}

	chConn, err := auditch.Open(ctx, cfg.ClickHouseDSN, nil)
	if err != nil {
		return fmt.Errorf("connect clickhouse: %w", err)
	}
	defer func() { _ = chConn.Close() }()

	granter, err := svcauth.DialClient(ctx, cfg.Archive.IAMPlatformAdminAddr, cfg.Archive.HydraTokenURL, cfg.Archive.HydraClientID,
		cfg.Archive.HydraClientSecret, svcauth.GatewayAudience, iamv1.NewIamPlatformAdminServiceClient)
	if err != nil {
		return fmt.Errorf("dial iam platform admin: %w", err)
	}
	storage, err := svcauth.DialClient(ctx, cfg.Archive.StorageAddr, cfg.Archive.HydraTokenURL, cfg.Archive.HydraClientID,
		cfg.Archive.HydraClientSecret, svcauth.GatewayAudience, storagev1.NewStorageServiceClient)
	if err != nil {
		return fmt.Errorf("dial storage: %w", err)
	}

	policies := auditrepo.NewRetentionPolicyRepository(pool)
	archiver := audit.NewArchiver(
		auditchrepo.NewEventRepository(chConn),
		auditrepo.NewArchiveRunRepository(pool),
		auditrepo.NewArchiveLocker(pool),
		audit.NewS3ObjectStore(granter, storage, cfg.S3Endpoint),
		signer,
		policies,
		audit.ArchiverConfig{Margin: cfg.Margin},
	)
	logger.InfoContext(ctx, "audit-admin archive: started", "signing_key_id", signer.KeyID(), "margin", cfg.Margin)
	return archiveAll(ctx, logger, policies, archiver)
}

// loadArchiveKeys reads the public-key bundle GetArchiveSigningKeys serves. No
// path means no keys (the deployment does not archive). A path that cannot be
// read or holds anything but public keys is an error: serving no or wrong keys
// would send tenants to verify against the wrong thing.
func loadArchiveKeys(path string) ([]auditarchive.PublicKey, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("audit-admin: read archive public keys %s: %w", path, err)
	}
	keys, err := auditarchive.ParsePublicKeysPEM(data)
	if err != nil {
		return nil, fmt.Errorf("audit-admin: archive public keys %s: %w", path, err)
	}
	return keys, nil
}
