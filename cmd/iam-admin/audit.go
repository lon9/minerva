package main

import (
	"context"
	"log/slog"
	"strings"

	"github.com/lon9/minerva/pkg/auditlog"
)

// newAuditRecorder connects IAM Admin to audit-writer (audit-log-design.md 3.1節,
// ADR-0050). With no AuditWriterAddr it returns a recorder that discards events,
// so a deployment without the Audit Log Service runs unchanged. The connection
// and its lifecycle are auditlog.Connect's; see it for how the returned shutdown
// function and ctx behave.
//
// The ingest token comes from IAM Admin's own Hydra client (the one
// InitializeServiceCatalog already uses), so no new credential is stored. As
// there, the token URL is derived from HydraPublicURL.
func newAuditRecorder(ctx context.Context, cfg config, logger *slog.Logger) (auditlog.Recorder, func(context.Context) error, error) {
	return auditlog.Connect(ctx, auditlog.SenderConfig{
		WriterAddr:    cfg.AuditWriterAddr,
		SourceService: cfg.AuditSourceService,
		TokenURL:      strings.TrimSuffix(cfg.HydraPublicURL, "/") + "/oauth2/token",
		ClientID:      cfg.HydraClientID,
		ClientSecret:  cfg.HydraClientSecret,
		Logger:        logger,
	})
}
