package main

import (
	"context"
	"log/slog"

	"github.com/lon9/minerva/pkg/auditlog"
)

// newAuditRecorder connects the audit sender; with no writer address it returns auditlog.Discard.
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
