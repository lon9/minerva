package main

import (
	"context"
	"log/slog"

	"github.com/lon9/minerva/pkg/auditlog"
)

// newAuditRecorder connects audit-admin to audit-writer (ADR-0050), so a
// retention policy change shows in the tenant's own trail. It authenticates as
// the audit-log-service ServiceAccount, the same client the archive bucket check
// uses. With no AuditWriterAddr it returns a recorder that discards events, so a
// deployment without a running writer runs unchanged.
func newAuditRecorder(ctx context.Context, cfg config, logger *slog.Logger) (auditlog.Recorder, func(context.Context) error, error) {
	if cfg.AuditWriterAddr == "" {
		logger.InfoContext(ctx, "audit-admin: audit recording is off (AUDIT_ADMIN_AUDIT_WRITER_ADDR is unset); retention policy changes are logged but not recorded as audit events")
	} else {
		logger.InfoContext(ctx, "audit-admin: audit recording is on", "writer", cfg.AuditWriterAddr, "source_service", cfg.AuditSourceService)
	}
	return auditlog.Connect(ctx, auditlog.SenderConfig{
		WriterAddr:    cfg.AuditWriterAddr,
		SourceService: cfg.AuditSourceService,
		TokenURL:      cfg.Archive.HydraTokenURL,
		ClientID:      cfg.Archive.HydraClientID,
		ClientSecret:  cfg.Archive.HydraClientSecret,
		Logger:        logger,
	})
}
