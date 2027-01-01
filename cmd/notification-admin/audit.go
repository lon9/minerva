package main

import (
	"context"
	"log/slog"

	"github.com/lon9/minerva/pkg/auditlog"
)

// newAuditRecorder connects Notification Service to audit-writer
// (audit-log-design.md 3.1節, ADR-0050). With no AuditWriterAddr it returns a
// recorder that discards events, so a deployment without the Audit Log
// Service runs unchanged. The connection and its lifecycle are
// auditlog.Connect's; see it for how the returned shutdown function and ctx
// behave.
func newAuditRecorder(ctx context.Context, cfg config, logger *slog.Logger) (auditlog.Recorder, func(context.Context) error, error) {
	return auditlog.Connect(ctx, auditlog.SenderConfig{
		WriterAddr:    cfg.AuditWriterAddr,
		SourceService: cfg.AuditSourceService,
		TokenURL:      cfg.HydraTokenURL,
		ClientID:      cfg.HydraClientID,
		ClientSecret:  cfg.HydraClientSecret,
		Logger:        logger,
	})
}
